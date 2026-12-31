// SPDX-License-Identifier: Apache-2.0

package providerwrapper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/kubernetesmanifest"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"

	"github.com/zclconf/go-cty/cty"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
)

// DefaultDataDir is the default directory for storing local data.
const DefaultDataDir = ".terraform"

// MetaKeyImportDefaultFalse names a configuration-only boolean that discovery
// seeds as false but the provider cannot recover from the remote API.
const MetaKeyImportDefaultFalse = "import_default_false"

const kubernetesManifestResourceType = "kubernetes_manifest"

type ProviderWrapper struct {
	ctx           context.Context
	cancelRefresh func()
	Provider      *providerproto.GRPCProvider
	Version       string // of the installed provider, for example 1.2.3
	client        *plugin.Client
	providerName  string
	config        cty.Value
	schema        *providerproto.GetProviderSchemaResponse
	retryCount    int
	retrySleepMs  int
	verbose       bool
}

func NewProviderWrapper(providerName string, providerConfig cty.Value, verbose bool, options ...map[string]int) (*ProviderWrapper, error) {
	return NewProviderWrapperWithEnv(providerName, providerConfig, verbose, nil, options...)
}

// NewProviderWrapperWithEnv starts a plugin with child-only KEY=value overrides.
func NewProviderWrapperWithEnv(providerName string, providerConfig cty.Value, verbose bool, env []string, options ...map[string]int) (*ProviderWrapper, error) {
	p := &ProviderWrapper{retryCount: 5, retrySleepMs: 300}
	p.providerName = providerName
	p.config = providerConfig
	p.verbose = verbose

	if len(options) > 0 {
		retryCount, hasOption := options[0]["retryCount"]
		if hasOption {
			p.retryCount = retryCount
		}
		retrySleepMs, hasOption := options[0]["retrySleepMs"]
		if hasOption {
			p.retrySleepMs = retrySleepMs
		}
	}

	if err := p.initProvider(env...); err != nil {
		p.Kill()
		return nil, err
	}
	return p, nil
}

func (p *ProviderWrapper) Kill() {
	if p != nil && p.client != nil {
		p.client.Kill()
	}
}

func (p *ProviderWrapper) GetSchema() *providerproto.GetProviderSchemaResponse {
	if p.schema != nil {
		return p.schema
	}
	// Only configuration publishes a snapshot on the wrapper. The protocol
	// client synchronizes cold lookups, including concurrent refreshes.
	r := p.Provider.GetProviderSchema()
	return &r
}

func (p *ProviderWrapper) GetReadOnlyAttributes(resourceTypes map[string]struct{}) (map[string][]string, error) {
	r := p.GetSchema()

	if r.Diagnostics.HasErrors() {
		return nil, importreport.ProviderFailure("provider schema", r.Diagnostics.Err())
	}
	readOnlyAttributes := make(map[string][]string, len(resourceTypes))
	for name := range resourceTypes {
		obj := r.ResourceTypes[name]
		if obj.Block == nil {
			return nil, fmt.Errorf("missing schema for %s", name)
		}
		keys := readOnlyPaths(nil, "", obj.Block.Attributes, obj.Block.BlockTypes)
		// The state has an ID of its own. Few types expect it as an argument.
		if id := obj.Block.Attributes["id"]; id == nil || !id.Required {
			keys = append(keys, "^id$")
		}
		slices.Sort(keys)
		readOnlyAttributes[name] = slices.Compact(keys)
	}
	return readOnlyAttributes, nil
}

// Only emit paths with unambiguous separators. Map keys may contain dots,
// so their descendants are filtered structurally by ReadOnlyMapFilter.
func readOnlyPaths(keys []string, prefix string, attrs map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock) []string {
	for name, attr := range attrs {
		path := prefix + regexp.QuoteMeta(name)
		if !attr.Optional && !attr.Required {
			keys = append(keys, "^"+path+"$")
		} else if nested := attr.NestedType; nested != nil && nested.Nesting != configschema.NestingMap {
			keys = readOnlyPaths(keys, elementPrefix(path, nested.Nesting), nested.Attributes, nil)
		}
	}
	for name, block := range blocks {
		path := prefix + regexp.QuoteMeta(name)
		if readOnlyBlock(block) {
			keys = append(keys, "^"+path+"$")
			continue
		}
		if block.Nesting != configschema.NestingMap {
			keys = readOnlyPaths(keys, elementPrefix(path, block.Nesting), block.Attributes, block.BlockTypes)
		}
	}
	return keys
}

func readOnlyBlock(block *configschema.NestedBlock) bool {
	if len(block.BlockTypes) != 0 || len(block.Attributes) == 0 {
		return false
	}
	for _, attr := range block.Attributes {
		if attr.Optional || attr.Required {
			return false
		}
	}
	return true
}

func elementPrefix(path string, nesting configschema.NestingMode) string {
	switch nesting {
	case configschema.NestingList, configschema.NestingSet:
		return path + `\.[0-9]+\.`
	default:
		return path + `\.`
	}
}

// MapFieldFilter follows only branches containing computed fields under maps.
// A leaf removes the field from the decoded configuration, never the state.
type MapFieldFilter []mapField

type mapField struct {
	name     string
	nesting  configschema.NestingMode
	children MapFieldFilter
}

// ReadOnlyMapFilter compiles once per resource type. Unlike a flat path,
// the decoded object distinguishes a dotted map key from nested fields.
func ReadOnlyMapFilter(block *configschema.Block) MapFieldFilter {
	return mapFieldFilter(block.Attributes, block.BlockTypes, false)
}

func mapFieldFilter(attrs map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock, insideMap bool) MapFieldFilter {
	var filter MapFieldFilter
	for name, attr := range attrs {
		if insideMap && !attr.Optional && !attr.Required {
			filter = append(filter, mapField{name: name})
		} else if obj := attr.NestedType; obj != nil {
			nested := mapFieldFilter(obj.Attributes, nil, insideMap || obj.Nesting == configschema.NestingMap)
			if len(nested) != 0 {
				filter = append(filter, mapField{name, obj.Nesting, nested})
			}
		}
	}
	for name, block := range blocks {
		if insideMap && readOnlyBlock(block) {
			filter = append(filter, mapField{name: name})
			continue
		}
		nested := mapFieldFilter(block.Attributes, block.BlockTypes, insideMap || block.Nesting == configschema.NestingMap)
		if len(nested) != 0 {
			filter = append(filter, mapField{name, block.Nesting, nested})
		}
	}
	return filter
}

// Apply removes only exact schema fields, not similarly named user map keys.
func (filter MapFieldFilter) Apply(value any) {
	fields, _ := value.(map[string]any)
	for _, field := range filter {
		if len(field.children) == 0 {
			delete(fields, field.name)
			continue
		}
		child := fields[field.name]
		switch field.nesting {
		case configschema.NestingMap:
			items, _ := child.(map[string]any)
			for _, item := range items {
				field.children.Apply(item)
			}
		case configschema.NestingList, configschema.NestingSet:
			items, _ := child.([]any)
			for _, item := range items {
				field.children.Apply(item)
			}
		default:
			field.children.Apply(child)
		}
	}
}

// ForRefresh shares the configured transport but never transfers plugin
// ownership to the worker batch. The returned cleanup runs after all workers.
func (p *ProviderWrapper) ForRefresh(ctx context.Context) (*ProviderWrapper, func()) {
	client, finish := p.Provider.ForRefresh(ctx)
	return &ProviderWrapper{
		Provider: client, Version: p.Version, schema: p.schema, ctx: client.Context(), cancelRefresh: finish,
		retryCount: p.retryCount, retrySleepMs: p.retrySleepMs, verbose: p.verbose,
	}, finish
}

// CancelRefresh interrupts sibling RPCs and retries after a session failure.
// It never cancels or kills the owning plugin.
func (p *ProviderWrapper) CancelRefresh() {
	if p.cancelRefresh != nil {
		p.cancelRefresh()
	}
}

// Crashed reports that the plugin ended before the batch did.
func (p *ProviderWrapper) Crashed() bool {
	return p != nil && p.ctx != nil && p.ctx.Err() != nil && errors.Is(context.Cause(p.ctx), providerproto.ErrPluginStopped)
}

// Wait paces slow reads and retries until the refresh batch is canceled.
func (p *ProviderWrapper) Wait(delay time.Duration) error {
	if p == nil || p.ctx == nil {
		time.Sleep(delay)
		return nil
	}
	if delay <= 0 || p.ctx.Err() != nil {
		return p.ctx.Err()
	}
	select {
	case <-p.ctx.Done():
	case <-time.After(delay):
	}
	return p.ctx.Err()
}

func (p *ProviderWrapper) Refresh(info *tfcompat.InstanceInfo, state *tfcompat.InstanceState) (*tfcompat.InstanceState, error) {
	if p.ctx != nil && p.ctx.Err() != nil {
		return nil, p.ctx.Err()
	}
	schema := p.GetSchema()
	if err := schema.Diagnostics.Err(); err != nil {
		return nil, importreport.ProviderFailure("provider schema", err)
	}
	resourceSchema, ok := schema.ResourceTypes[info.Type]
	if !ok || resourceSchema.Block == nil {
		return nil, fmt.Errorf("missing schema for resource type %q", info.Type)
	}

	var result providerproto.ReadResourceResponse
	var readErr error
	importFirst := state != nil && state.Meta[tfcompat.MetaKeyImportBeforeRead] == true
	if !importFirst {
		result, readErr = p.readDiscoveryState(info.Type, state, schema.ResourceType(resourceSchema.Block))
		if readErr != nil && terminalReadError(readErr) {
			return nil, fmt.Errorf("read %s: %w", info.Type, readErr)
		}
	}

	imported := importFirst || readErr != nil
	if imported {
		if p.ctx != nil && p.ctx.Err() != nil {
			return nil, p.ctx.Err()
		}
		verified, importErr := p.importResourceState(info.Type, state)
		if importErr != nil {
			if importFirst {
				return nil, fmt.Errorf("import %s: %w", info.Type, importErr)
			}
			return nil, fmt.Errorf("refresh %s: %w; import fallback failed: %w", info.Type, readErr, importErr)
		}
		result = verified
	}

	next := tfcompat.NewInstanceStateShimmedFromValue(state.RestoreDiscovered(result.NewState), schema.ResourceType(resourceSchema.Block), int(resourceSchema.Version))
	next.Private = result.Private
	next.Identity = result.Identity
	preserveKubernetesManifestID(info.Type, next, state)
	preservePriorStateID(next, state, resourceSchema.Block)
	preserveImportID(next, state)
	if next.ID == "" {
		return nil, fmt.Errorf("refresh %s: provider read returned no resource ID", info.Type)
	}
	if imported {
		populateKubernetesManifestFromObject(info.Type, resourceSchema.Block, next)
	}
	return next, nil
}

func (p *ProviderWrapper) readDiscoveryState(resourceType string, state *tfcompat.InstanceState, typ cty.Type) (providerproto.ReadResourceResponse, error) {
	prior, err := state.AttrsAsObjectValue(typ)
	if err != nil {
		if p.verbose {
			log.Printf("cannot prepare prior state for %q; trying import fallback", resourceType)
		}
		return providerproto.ReadResourceResponse{}, fmt.Errorf("prepare prior state: %w", err)
	}
	req := providerproto.ReadResourceRequest{TypeName: resourceType, PriorState: prior, Timeout: 5 * time.Minute}
	if state != nil {
		req.Private = state.Private
		req.CurrentIdentity = state.Identity
	}
	return p.readPriorState(resourceType, "trying import fallback", func() providerproto.ReadResourceResponse {
		return p.Provider.ReadResource(req)
	})
}

func terminalReadError(err error) bool {
	if errors.Is(err, context.Canceled) {
		return true
	}
	switch status.Code(err) {
	case codes.Unauthenticated, codes.PermissionDenied, codes.Canceled:
		return true
	}
	return importreport.ClassifyError(err) == importreport.CategoryAuth
}

// Positive retry counts have historically been total attempts. Even with
// retries disabled the provider must read the discovery seed once.
func (p *ProviderWrapper) readPriorState(resourceType, onFailure string, read func() providerproto.ReadResourceResponse) (providerproto.ReadResourceResponse, error) {
	attempts := max(1, p.retryCount)
	delay := time.Duration(max(0, p.retrySleepMs)) * time.Millisecond
	for attempt := 1; ; attempt++ {
		if p.ctx != nil && p.ctx.Err() != nil {
			return providerproto.ReadResourceResponse{}, p.ctx.Err()
		}
		resp := read()
		verified, err := checkedRead(resp)
		if err == nil || terminalReadError(err) {
			return verified, err
		}

		retry := attempt < attempts && resp.Diagnostics.HasErrors()
		if p.verbose {
			// Provider diagnostics can contain IDs, credentials and state. Only
			// report the error category and the action we are about to take.
			category := importreport.ClassifyError(err)
			if retry {
				log.Printf("provider read %q failed (attempt %d/%d, category=%s); retrying in %s", resourceType, attempt, attempts, category, delay)
			} else {
				log.Printf("provider read %q failed (attempt %d/%d, category=%s); %s", resourceType, attempt, attempts, category, onFailure)
			}
		}
		if !retry {
			return providerproto.ReadResourceResponse{}, err
		}
		if err := p.Wait(delay); err != nil {
			return providerproto.ReadResourceResponse{}, err
		}
	}
}

func checkedRead(resp providerproto.ReadResourceResponse) (providerproto.ReadResourceResponse, error) {
	if err := resp.Diagnostics.Err(); err != nil {
		return providerproto.ReadResourceResponse{}, err
	}
	if resp.NewState.IsNull() {
		return providerproto.ReadResourceResponse{}, errors.New("provider read returned null state")
	}
	if !resp.NewState.IsWhollyKnown() {
		return providerproto.ReadResourceResponse{}, errors.New("provider read returned unknown values")
	}
	return resp, nil
}

func (p *ProviderWrapper) importResourceState(resourceType string, state *tfcompat.InstanceState) (providerproto.ReadResourceResponse, error) {
	id := ""
	if state != nil {
		id = state.ID
		if metaImportID, ok := state.Meta["import_id"].(string); ok && metaImportID != "" {
			id = metaImportID
		}
	}
	resp := p.Provider.ImportResourceState(providerproto.ImportResourceStateRequest{TypeName: resourceType, ID: id})
	if err := resp.Diagnostics.Err(); err != nil {
		return providerproto.ReadResourceResponse{}, err
	}
	if n := len(resp.ImportedResources); n != 1 {
		return providerproto.ReadResourceResponse{}, fmt.Errorf("import returned %d resources, expected exactly one", n)
	}
	seed := resp.ImportedResources[0]
	if seed.TypeName != resourceType {
		return providerproto.ReadResourceResponse{}, fmt.Errorf("import returned type %q, expected %q", seed.TypeName, resourceType)
	}
	if seed.State.IsNull() {
		return providerproto.ReadResourceResponse{}, errors.New("import returned null state")
	}
	if !seed.State.IsWhollyKnown() {
		return providerproto.ReadResourceResponse{}, errors.New("import returned unknown values")
	}

	// Retry reads of the same typed import seed, never the import itself.
	req := providerproto.ReadResourceRequest{
		TypeName:        resourceType,
		PriorState:      importPriorState(seed.State, state),
		Private:         seed.Private,
		CurrentIdentity: seed.Identity,
		Timeout:         5 * time.Minute,
	}
	verified, err := p.readPriorState(resourceType, "verification failed", func() providerproto.ReadResourceResponse {
		return p.Provider.ReadResource(req)
	})
	if err != nil {
		return providerproto.ReadResourceResponse{}, fmt.Errorf("read imported resource: %w", err)
	}
	return verified, nil
}

// Let the provider verify the same safe default as on a direct read. Never
// merge arbitrary discovery attributes or replace an explicit imported value.
func importPriorState(imported cty.Value, discovery *tfcompat.InstanceState) cty.Value {
	if discovery == nil {
		return imported
	}
	key, _ := discovery.Meta[MetaKeyImportDefaultFalse].(string)
	if key == "" || discovery.Attributes[key] != "false" || !imported.Type().HasAttribute(key) {
		return imported
	}
	if value := imported.GetAttr(key); value.Type() != cty.Bool || !value.IsNull() {
		return imported
	}
	attrs := imported.AsValueMap()
	attrs[key] = cty.False
	return cty.ObjectVal(attrs)
}

func preserveKubernetesManifestID(resourceType string, next *tfcompat.InstanceState, previous *tfcompat.InstanceState) {
	if resourceType != kubernetesManifestResourceType || next == nil || next.ID != "" || previous == nil {
		return
	}
	next.ID = previous.ID
}

// A type without an id attribute cannot return an ID. For other types, a missing
// ID is an error unless discovery marked the state.
func preservePriorStateID(next, previous *tfcompat.InstanceState, block *configschema.Block) {
	if next == nil || next.ID != "" || previous == nil || previous.ID == "" {
		return
	}
	preserveID, _ := previous.Meta[tfcompat.MetaKeyPreserveIDAfterRefresh].(bool)
	if _, hasID := block.Attributes["id"]; hasID && !preserveID {
		return
	}
	next.ID = previous.ID
}

// Cleanup after the refresh still has to tell objects apart that share an ID
// below different parents. State files never contain this key.
func preserveImportID(next *tfcompat.InstanceState, previous *tfcompat.InstanceState) {
	if previous == nil {
		return
	}
	if importID, _ := previous.Meta["import_id"].(string); importID != "" {
		next.Meta["import_id"] = importID
	}
}

func populateKubernetesManifestFromObject(resourceType string, block *configschema.Block, state *tfcompat.InstanceState) {
	if resourceType != kubernetesManifestResourceType || state == nil || len(state.TypedAttributes) == 0 {
		return
	}

	var attributes map[string]json.RawMessage
	if err := json.Unmarshal(state.TypedAttributes, &attributes); err != nil {
		return
	}
	manifest, err := tfcompat.DynamicValue(attributes["manifest"])
	if err != nil || manifestHasValue(manifest) {
		return
	}
	value, err := tfcompat.DynamicValue(attributes["object"])
	object, _ := value.(map[string]any)
	if err != nil || len(object) == 0 {
		return
	}
	if attributes["manifest"], err = tfcompat.MarshalDynamic(kubernetesmanifest.ConfigFromObject(object)); err != nil {
		return
	}
	// The importer returns null for absent blocks, but Terraform compares the
	// state with a configuration, where an absent block is an empty list.
	for name, nested := range block.BlockTypes {
		if nested.Nesting == configschema.NestingList && string(attributes[name]) == "null" {
			attributes[name] = json.RawMessage("[]")
		}
	}
	raw, err := json.Marshal(attributes)
	if err != nil {
		return
	}
	state.SetTypedAttributes(raw)
}

func manifestHasValue(value interface{}) bool {
	switch value := value.(type) {
	case nil:
		return false
	case map[string]interface{}:
		return len(value) > 0
	default:
		return true
	}
}

// go-plugin waits for Shutdown before starting its process-exit timer.
// Bound the RPC itself if the plugin is no longer responding.
const pluginServiceConfig = `{
	"methodConfig":[{"name":[{"service":"plugin.GRPCController","method":"Shutdown"}],"timeout":"2s"}]
}`

func setPluginEnvironment(cmd *exec.Cmd, overrides []string) {
	if len(overrides) != 0 {
		// os/exec gives the last occurrence precedence. go-plugin would
		// otherwise append the host environment *after* the override.
		cmd.Env = append(os.Environ(), overrides...)
	}
}

func (p *ProviderWrapper) initProvider(overrides ...string) error {
	providerFilePath, err := getProviderFileName(p.providerName)
	if err != nil {
		return err
	}
	p.Version = packageVersion(providerFilePath)
	// Plugin stderr and trace records may contain request bodies and auth
	// headers. Verbose mode reports classified retries, not raw plugin logs.
	cmd := exec.Command(providerFilePath)
	setPluginEnvironment(cmd, overrides)
	p.client = plugin.NewClient(
		&plugin.ClientConfig{
			Cmd:              cmd,
			SkipHostEnv:      len(overrides) != 0,
			HandshakeConfig:  providerproto.Handshake,
			VersionedPlugins: providerproto.VersionedPlugins,
			Logger:           hclog.NewNullLogger(),
			AllowedProtocols: []plugin.Protocol{plugin.ProtocolGRPC},
			AutoMTLS:         true,
			GRPCDialOptions:  []grpc.DialOption{grpc.WithDefaultServiceConfig(pluginServiceConfig)},
		})
	rpcClient, err := p.client.Client()
	if err != nil {
		return importreport.ProviderFailure("plugin startup", err)
	}
	raw, err := rpcClient.Dispense(providerproto.ProviderPluginName)
	if err != nil {
		return importreport.ProviderFailure("plugin handshake", err)
	}

	p.Provider = raw.(*providerproto.GRPCProvider)

	return p.configureProvider()
}

// Restart starts a replacement with child-only environment overrides (KEY=value).
func (p *ProviderWrapper) Restart(overrides ...string) error {
	replacement := &ProviderWrapper{
		providerName: p.providerName,
		config:       p.config,
		retryCount:   p.retryCount,
		retrySleepMs: p.retrySleepMs,
		verbose:      p.verbose,
	}
	if err := replacement.initProvider(overrides...); err != nil {
		replacement.Kill()
		return err
	}

	if p.client != nil {
		p.client.Kill()
	}
	p.Provider = replacement.Provider
	p.client = replacement.client
	p.schema = replacement.schema
	p.Version = replacement.Version
	return nil
}

func (p *ProviderWrapper) configureProvider() error {
	p.schema = p.GetSchema()
	if err := p.schema.Diagnostics.Err(); err != nil {
		return importreport.ProviderFailure("provider schema", err)
	}
	config, err := p.schema.Provider.Block.CoerceValue(p.config)
	if err != nil {
		return err
	}
	configureResp := p.Provider.ConfigureProvider(providerproto.ConfigureProviderRequest{
		TerraformVersion: tfcompat.TerraformVersion,
		Config:           config,
	})
	if configureResp.Diagnostics.HasErrors() {
		return importreport.ProviderFailure("provider configuration", configureResp.Diagnostics.Err())
	}
	return nil
}
