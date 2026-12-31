// SPDX-License-Identifier: Apache-2.0

// Package statecompat compares the configuration and the state that Terraformer
// writes for a resource type with what its provider plugin accepts. It invents
// the values, so it needs neither an API nor credentials.
package statecompat

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/chenrui333/terraformer/tests/isolation"
	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
	"github.com/zclconf/go-cty/cty/msgpack"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protowire"
)

// Plugin is a running provider. It is not configured unless Configure was called.
type Plugin struct {
	version  string // selects the recorded defaults
	path     string
	config   []byte // for a restart
	client   *plugin.Client
	conn     *grpc.ClientConn
	provider *providerproto.GRPCProvider
	service  string // "/tfplugin5.Provider/" or "/tfplugin6.Provider/"
	validate string
	// While lenient, production code sees a provider without objections. It
	// then writes everything, even for values that no provider accepts.
	lenient atomic.Bool
	work    atomic.Int64 // calls, to stop before a large type takes too long
	answers sync.Map     // to calls for the current type, by checksum
	stored  atomic.Int64 // bytes in answers
	launch  func() error // start, or what a test does instead
}

func (p *Plugin) intercept(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, options ...grpc.CallOption) error {
	p.work.Add(1)
	if _, own := reply.(*rawMessage); !own && p.lenient.Load() && strings.Contains(method, "/ValidateResource") {
		return nil
	}
	return invoke(ctx, method, req, reply, conn, options...)
}

// The production client omits the calls that only this check makes, so keep the
// connection next to it.
type capture struct {
	plugin.GRPCPlugin
	plugin.Plugin
	conn    **grpc.ClientConn
	version *int
	number  int
}

func (c *capture) GRPCClient(ctx context.Context, broker *plugin.GRPCBroker, conn *grpc.ClientConn) (any, error) {
	*c.conn, *c.version = conn, c.number
	return c.GRPCPlugin.GRPCClient(ctx, broker, conn)
}

func (c *capture) GRPCServer(*plugin.GRPCBroker, *grpc.Server) error {
	return errors.New("not a server")
}

// Start runs the plugin at path. A plugin can send requests, so this fails on a
// machine that has any interface except loopback, or outside the harness.
func Start(path, version string) (*Plugin, error) {
	if err := isolation.Require(); err != nil {
		return nil, err
	}
	p := &Plugin{path: path, version: version}
	p.launch = p.start
	return p, p.start()
}

func (p *Plugin) start() error {
	var version int
	sets := make(map[int]plugin.PluginSet)
	for number, set := range providerproto.VersionedPlugins {
		original := set[providerproto.ProviderPluginName]
		sets[number] = plugin.PluginSet{providerproto.ProviderPluginName: &capture{
			GRPCPlugin: original.(plugin.GRPCPlugin), Plugin: original, conn: &p.conn, version: &version, number: number,
		}}
	}
	cmd := exec.Command(p.path) //nolint:gosec // the caller installed this plugin
	// The environment of the user can hold real credentials.
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "TMPDIR=" + os.TempDir(), "AWS_EC2_METADATA_DISABLED=true", "CHECKPOINT_DISABLE=1"}
	// Plugins write all their logs unless told otherwise, and leave the choice to
	// Terraform. For a large type this takes most of the time.
	for _, name := range []string{"", "_FRAMEWORK", "_PROTO", "_HELPER_SCHEMA", "_HELPER_RESOURCE", "_MUX"} {
		cmd.Env = append(cmd.Env, "TF_LOG_SDK"+name+"=off")
	}
	// TF_LOG itself changes how the Google provider connects.
	cmd.Env = append(cmd.Env, "TF_LOG_PROVIDER=off")
	p.client = plugin.NewClient(&plugin.ClientConfig{
		Cmd: cmd, SkipHostEnv: true, HandshakeConfig: providerproto.Handshake, VersionedPlugins: sets,
		Logger: hclog.NewNullLogger(), AllowedProtocols: []plugin.Protocol{plugin.ProtocolGRPC}, AutoMTLS: true,
		StartTimeout: 3 * time.Minute, GRPCDialOptions: []grpc.DialOption{grpc.WithUnaryInterceptor(p.intercept)},
	})
	connection, err := p.client.Client()
	if err != nil {
		return err
	}
	raw, err := connection.Dispense(providerproto.ProviderPluginName)
	if err != nil {
		return err
	}
	p.provider = raw.(*providerproto.GRPCProvider)
	p.service, p.validate = "/tfplugin5.Provider/", "ValidateResourceTypeConfig"
	if version == 6 {
		p.service, p.validate = "/tfplugin6.Provider/", "ValidateResourceConfig"
	}
	return p.provider.GetProviderSchema().Diagnostics.Err()
}

// Close ends the plugin.
func (p *Plugin) Close() { p.client.Kill() }

// restart replaces a plugin that a call has crashed.
func (p *Plugin) restart() error {
	if p.client == nil {
		return nil // A test serves it.
	}
	p.client.Kill()
	if err := p.launch(); err != nil || p.config == nil {
		return err
	}
	return p.configure()
}

// Configure passes synthetic settings to the provider. Many providers of the old
// plugin SDK need them to plan. If the provider refuses them, it says why and
// starts again without.
func (p *Plugin) Configure(settings []byte) (refusal string, err error) {
	block := p.Schema().Provider.Block
	value, err := ctyjson.Unmarshal(settings, block.ImpliedType())
	if err != nil {
		return "", err
	}
	if value, err = block.CoerceValue(value); err != nil {
		return "", err
	}
	raw, err := encodeValue(value, block.ImpliedType())
	if err != nil {
		return "", err
	}
	p.config = appendBytes(appendBytes(nil, 1, []byte(tfcompat.TerraformVersion)), 2, raw)
	if err := p.configure(); err != nil {
		p.config = nil
		return reasonFor(err, "is configured"), p.restart()
	}
	return "", nil
}

func (p *Plugin) configure() error {
	method := "Configure"
	if p.service == "/tfplugin6.Provider/" {
		method = "ConfigureProvider"
	}
	resp, err := p.invoke(method, p.config) // A retry would configure it again.
	if err != nil {
		return err
	}
	if found := problems(resp, 1); len(found) != 0 {
		return errors.New(found[0].String())
	}
	return nil
}

// Wrapper gives production code the schema of the plugin.
func (p *Plugin) Wrapper() *providerwrapper.ProviderWrapper {
	return &providerwrapper.ProviderWrapper{Provider: p.provider, Version: p.version}
}

// Schema is the schema that Terraformer decodes from the plugin.
func (p *Plugin) Schema() providerproto.GetProviderSchemaResponse {
	return p.provider.GetProviderSchema()
}

// Problem is an error that a provider reports. A path has attribute names and
// list indexes; providers leave out the elements of a set.
type Problem struct {
	Path    []string
	Message string
	planned bool // The provider reports it for a plan, so only for a valid configuration.
}

func (p Problem) String() string {
	if len(p.Path) == 0 {
		return p.Message
	}
	return strings.Join(p.Path, ".") + ": " + p.Message
}

// errCrashed means that the plugin did not answer.
var errCrashed = errors.New("the plugin stopped or did not answer")

// Validate asks the provider to check a configuration.
func (p *Plugin) Validate(kind string, config cty.Value, typ cty.Type) ([]Problem, error) {
	value, err := encodeValue(config, typ)
	if err != nil {
		return nil, err
	}
	var req []byte
	req = appendBytes(req, 1, []byte(kind))
	req = appendBytes(req, 2, value)
	resp, err := p.ask(p.validate, req)
	if err != nil {
		return nil, err
	}
	return problems(resp, 1), nil
}

// Upgrade passes the attributes of a state file to the provider as Terraform
// does before every plan.
func (p *Plugin) Upgrade(kind string, version uint64, attributes []byte, typ cty.Type) (cty.Value, []Problem, error) {
	var req []byte
	req = appendBytes(req, 1, []byte(kind))
	req = protowire.AppendTag(req, 2, protowire.VarintType)
	req = protowire.AppendVarint(req, version)
	req = appendBytes(req, 3, appendBytes(nil, 1, attributes))
	resp, err := p.call("UpgradeResourceState", req)
	if err != nil {
		return cty.NilVal, nil, err
	}
	if found := problems(resp, 2); len(found) != 0 {
		return cty.NilVal, found, nil
	}
	value, err := decodeValue(field(resp, 1), typ)
	return value, nil, err
}

// Planned is the answer to a plan request.
type Planned struct {
	State    cty.Value
	Legacy   bool     // the provider uses the old SDK, where an empty value means unset
	Replace  bool     // Terraform and OpenTofu would replace the object
	Reasons  []string // the arguments for that
	Problems []Problem
}

// Plan asks for the changes that lead from prior to config.
func (p *Plugin) Plan(kind string, prior, proposed, config cty.Value, typ cty.Type) (Planned, error) {
	var req []byte
	req = appendBytes(req, 1, []byte(kind))
	for i, value := range []cty.Value{prior, proposed, config} {
		raw, err := encodeValue(value, typ)
		if err != nil {
			return Planned{}, err
		}
		req = appendBytes(req, protowire.Number(i+2), raw)
	}
	resp, err := p.ask("PlanResourceChange", req)
	if err != nil {
		return Planned{}, err
	}
	planned := Planned{Legacy: len(field(resp, 5)) != 0, Problems: problems(resp, 4)}
	if len(planned.Problems) != 0 {
		return planned, nil
	}
	if planned.State, err = decodeValue(field(resp, 1), typ); err != nil || prior.IsNull() {
		return planned, err
	}
	block := p.Schema().ResourceTypes[kind].Block
	eachField(resp, func(number protowire.Number, raw []byte) {
		if number != 2 {
			return
		}
		path := attributePath(raw)
		counts, err := replaces(prior, planned.State, path)
		if err != nil {
			planned.Problems = append(planned.Problems, Problem{Message: "replaces the object for an argument that does not exist: " + pathName(path)})
		}
		if counts || writeOnly(block, path) {
			planned.Replace, planned.Reasons = true, append(planned.Reasons, pathName(path))
		}
	})
	return planned, nil
}

// replaces reports whether Terraform and OpenTofu follow a provider that names
// an argument as a reason to replace an object. They drop the reason if the
// value stays the same. New plugin SDKs name many of those, because they
// compare values before they know all of them.
func replaces(prior, planned cty.Value, path cty.Path) (bool, error) {
	was, missing := hcl.ApplyPath(prior, path, nil)
	next, absent := hcl.ApplyPath(planned, path, nil)
	if missing.HasErrors() && absent.HasErrors() {
		return false, absent
	}
	if missing.HasErrors() {
		was = cty.NullVal(next.Type())
	}
	if absent.HasErrors() {
		next = cty.NullVal(was.Type())
	}
	same := next.Equals(was)
	return !same.IsKnown() || same.False(), nil
}

// writeOnly reports an argument that no state has, so its values never differ.
func writeOnly(block *configschema.Block, path cty.Path) bool {
	var attributes map[string]*configschema.Attribute
	var attribute *configschema.Attribute
	if block != nil {
		attributes = block.Attributes
	}
	for _, step := range path {
		name, ok := step.(cty.GetAttrStep)
		if !ok {
			continue
		}
		if attribute, ok = attributes[name.Name]; ok {
			if attributes, block = nil, nil; attribute.NestedType != nil {
				attributes = attribute.NestedType.Attributes
			}
			continue
		}
		if block == nil || block.BlockTypes[name.Name] == nil {
			return false
		}
		block = &block.BlockTypes[name.Name].Block
		attributes = block.Attributes
	}
	return attribute != nil && attribute.WriteOnly
}

func attributePath(raw []byte) (path cty.Path) {
	eachField(raw, func(_ protowire.Number, step []byte) {
		eachField(step, func(selector protowire.Number, value []byte) {
			switch selector {
			case 1:
				path = path.GetAttr(string(value))
			case 2:
				path = path.IndexString(string(value))
			case 3:
				index, _ := protowire.ConsumeVarint(value)
				path = path.Index(cty.NumberUIntVal(index))
			}
		})
	})
	return path
}

func (p *Plugin) call(method string, req []byte) ([]byte, error) {
	resp, err := p.invoke(method, req)
	if err != nil && strings.Contains(err.Error(), "dial unix") && p.restart() == nil {
		// The last call answered, but its plugin crashed right after that.
		return p.invoke(method, req)
	}
	return resp, err
}

// Calls counts the calls to the provider, but not the repeated ones.
func (p *Plugin) Calls() int64 { return p.work.Load() }

// ask repeats no call for the same configuration and state. Each stage and each
// generator asks about them, and the answer does not depend on anything else.
func (p *Plugin) ask(method string, req []byte) ([]byte, error) {
	sum := sha256.New()
	sum.Write([]byte(method))
	sum.Write(req)
	key := [sha256.Size]byte(sum.Sum(nil))
	if resp, ok := p.answers.Load(key); ok {
		return resp.([]byte), nil
	}
	resp, err := p.call(method, req)
	if err == nil && p.stored.Add(int64(len(resp))) < maxStored {
		p.answers.Store(key, resp)
	}
	return resp, err
}

const maxStored = 128 << 20

// forget frees the answers before the next type.
func (p *Plugin) forget() {
	p.answers.Clear()
	p.stored.Store(0)
}

func (p *Plugin) invoke(method string, req []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	in, out := rawMessage(req), rawMessage(nil)
	if err := p.conn.Invoke(ctx, p.service+method, &in, &out, grpc.ForceCodec(rawCodec{})); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errCrashed, method, err)
	}
	return out, nil
}

type rawMessage []byte

// rawCodec sends messages that are encoded already. Both protocols number the
// fields of these messages alike.
type rawCodec struct{}

func (rawCodec) Name() string                  { return "proto" }
func (rawCodec) Marshal(v any) ([]byte, error) { return *v.(*rawMessage), nil }
func (rawCodec) Unmarshal(data []byte, v any) error {
	*v.(*rawMessage) = append(rawMessage(nil), data...)
	return nil
}

func appendBytes(b []byte, number protowire.Number, value []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(b, number, protowire.BytesType), value)
}

// eachField passes the content of every field. A varint keeps its encoding.
func eachField(b []byte, visit func(protowire.Number, []byte)) {
	for len(b) > 0 {
		number, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return
		}
		b = b[n:]
		size := protowire.ConsumeFieldValue(number, typ, b)
		if size < 0 {
			return
		}
		value := b[:size]
		if typ == protowire.BytesType {
			value, _ = protowire.ConsumeBytes(value)
		}
		visit(number, value)
		b = b[size:]
	}
}

func field(b []byte, number protowire.Number) (value []byte) {
	eachField(b, func(n protowire.Number, v []byte) {
		if n == number {
			value = v
		}
	})
	return value
}

// itemPath is a path in the message itself, such as "rule[0].action[0].type".
var itemPath = regexp.MustCompile(`\b[a-z][a-z0-9_]*(?:\[[0-9]+\](?:\.[a-z][a-z0-9_]*)?)+`)

func problems(resp []byte, number protowire.Number) []Problem {
	var found []Problem
	eachField(resp, func(n protowire.Number, diag []byte) {
		if n != number {
			return
		}
		if severity, _ := protowire.ConsumeVarint(field(diag, 1)); severity != 1 {
			return
		}
		problem := Problem{Message: string(field(diag, 2))}
		if detail := string(field(diag, 3)); detail != "" {
			problem.Message += ": " + detail
		}
		problem.Message = withoutItems(problem.Message)
		eachField(field(diag, 4), func(_ protowire.Number, step []byte) {
			eachField(step, func(selector protowire.Number, value []byte) {
				if selector == 3 {
					index, _ := protowire.ConsumeVarint(value)
					problem.Path = append(problem.Path, strconv.FormatUint(index, 10))
				} else {
					problem.Path = append(problem.Path, string(value))
				}
			})
		})
		if match := itemPath.FindString(problem.Message); len(problem.Path) == 0 {
			problem.Path = strings.FieldsFunc(match, func(r rune) bool { return strings.ContainsRune("[].", r) })
		}
		found = append(found, problem)
	})
	// The old plugin SDK validates arguments in random order.
	slices.SortStableFunc(found, func(a, b Problem) int { return strings.Compare(a.String(), b.String()) })
	return found
}

// withoutItems shortens the items of a set in a message. They repeat all generated
// values, so their texts would look like hints.
func withoutItems(message string) string {
	const start = "[Value("
	from := 0
	for {
		at := strings.Index(message[from:], start)
		if at < 0 {
			return message
		}
		from += at + len(start)
		open, end := 1, from
		for ; end < len(message) && open > 0; end++ {
			switch message[end] {
			case '(':
				open++
			case ')':
				open--
			}
		}
		if open > 0 {
			return message[:from]
		}
		message = message[:from] + message[end-1:]
	}
}

func encodeValue(value cty.Value, typ cty.Type) ([]byte, error) {
	raw, err := msgpack.Marshal(value, typ)
	return appendBytes(nil, 1, raw), err
}

func decodeValue(raw []byte, typ cty.Type) (cty.Value, error) {
	if packed := field(raw, 1); len(packed) != 0 {
		return msgpack.Unmarshal(packed, typ)
	}
	if text := field(raw, 2); len(text) != 0 {
		return ctyjson.Unmarshal(text, typ)
	}
	return cty.NullVal(typ), nil
}
