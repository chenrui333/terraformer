// SPDX-License-Identifier: Apache-2.0

// Package statecompat compares the configuration and the state that Terraformer
// writes for a resource type with what its provider plugin accepts. It invents
// the values, so it needs neither an API nor credentials.
package statecompat

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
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

// Start runs the plugin at path.
func Start(path, version string) (*Plugin, error) {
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
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + os.TempDir(), "TMPDIR=" + os.TempDir(), "AWS_EC2_METADATA_DISABLED=true", "CHECKPOINT_DISABLE=1"}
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
// starts again without. A provider can send requests from here on, so this fails
// on a machine that has any interface except loopback.
func (p *Plugin) Configure(settings []byte) (refusal string, err error) {
	if err := requireNoNetwork(interfaces()); err != nil {
		return "", err
	}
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

var interfaces = net.Interfaces // Tests replace it.

func requireNoNetwork(found []net.Interface, err error) error {
	if err != nil {
		return err
	}
	for _, i := range found {
		if i.Flags&net.FlagLoopback == 0 {
			return fmt.Errorf("interface %s could reach a network; run tests/providers/qualify.py", i.Name)
		}
	}
	return nil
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
	resp, err := p.call(p.validate, req)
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
	Legacy   bool // the provider uses the old SDK, where an empty value means unset
	Replace  bool // the change needs a new object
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
	resp, err := p.call("PlanResourceChange", req)
	if err != nil {
		return Planned{}, err
	}
	planned := Planned{Legacy: len(field(resp, 5)) != 0, Replace: field(resp, 2) != nil, Problems: problems(resp, 4)}
	if len(planned.Problems) == 0 {
		planned.State, err = decodeValue(field(resp, 1), typ)
	}
	return planned, err
}

func (p *Plugin) call(method string, req []byte) ([]byte, error) {
	resp, err := p.invoke(method, req)
	if err != nil && strings.Contains(err.Error(), "dial unix") && p.restart() == nil {
		// The last call answered, but its plugin crashed right after that.
		return p.invoke(method, req)
	}
	return resp, err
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
		found = append(found, problem)
	})
	// The old plugin SDK validates arguments in random order.
	slices.SortStableFunc(found, func(a, b Problem) int { return strings.Compare(a.String(), b.String()) })
	return found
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
