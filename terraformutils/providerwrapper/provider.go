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
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/kubernetesmanifest"
	"github.com/chenrui333/terraformer/terraformutils/terraformerstring"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/chenrui333/terraformer/terraformutils/typedjson"

	"github.com/zclconf/go-cty/cty"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
)

// DefaultDataDir is the default directory for storing local data.
const DefaultDataDir = ".terraform"

const kubernetesManifestResourceType = "kubernetes_manifest"

type ProviderWrapper struct {
	ctx          context.Context
	Provider     *providerproto.GRPCProvider
	client       *plugin.Client
	rpcClient    plugin.ClientProtocol
	providerName string
	config       cty.Value
	schema       *providerproto.GetProviderSchemaResponse
	retryCount   int
	retrySleepMs int
	verbose      bool
}

func NewProviderWrapper(providerName string, providerConfig cty.Value, verbose bool, options ...map[string]int) (*ProviderWrapper, error) {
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

	if err := p.initProvider(verbose); err != nil {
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
	if p.schema == nil {
		r := p.Provider.GetProviderSchema()
		p.schema = &r
	}
	return p.schema
}

func (p *ProviderWrapper) GetReadOnlyAttributes(resourceTypes []string) (map[string][]string, error) {
	r := p.GetSchema()

	if r.Diagnostics.HasErrors() {
		return nil, r.Diagnostics.Err()
	}
	readOnlyAttributes := map[string][]string{}
	for resourceName, obj := range r.ResourceTypes {
		if terraformerstring.ContainsString(resourceTypes, resourceName) {
			readOnlyAttributes[resourceName] = append(readOnlyAttributes[resourceName], "^id$")
			for k, v := range obj.Block.Attributes {
				if !v.Optional && !v.Required {
					if v.Type.IsListType() || v.Type.IsSetType() {
						readOnlyAttributes[resourceName] = append(readOnlyAttributes[resourceName], "^"+k+"\\.(.*)")
					} else {
						readOnlyAttributes[resourceName] = append(readOnlyAttributes[resourceName], "^"+k+"$")
					}
				}
			}
			readOnlyAttributes[resourceName] = p.readObjBlocks(obj.Block.BlockTypes, readOnlyAttributes[resourceName], "-1")
		}
	}
	return readOnlyAttributes, nil
}

func (p *ProviderWrapper) readObjBlocks(block map[string]*configschema.NestedBlock, readOnlyAttributes []string, parent string) []string {
	for k, v := range block {
		if len(v.BlockTypes) > 0 {
			if parent == "-1" {
				readOnlyAttributes = p.readObjBlocks(v.BlockTypes, readOnlyAttributes, k)
			} else {
				readOnlyAttributes = p.readObjBlocks(v.BlockTypes, readOnlyAttributes, parent+"\\.[0-9]+\\."+k)
			}
		}
		fieldCount := 0
		for key, l := range v.Attributes {
			if !l.Optional && !l.Required {
				fieldCount++
				switch v.Nesting {
				case configschema.NestingList:
					if parent == "-1" {
						readOnlyAttributes = append(readOnlyAttributes, "^"+k+"\\.[0-9]+\\."+key+"($|\\.[0-9]+|\\.#)")
					} else {
						readOnlyAttributes = append(readOnlyAttributes, "^"+parent+"\\.(.*)\\."+key+"$")
					}
				case configschema.NestingSet:
					if parent == "-1" {
						readOnlyAttributes = append(readOnlyAttributes, "^"+k+"\\.[0-9]+\\."+key+"$")
					} else {
						readOnlyAttributes = append(readOnlyAttributes, "^"+parent+"\\.(.*)\\."+key+"($|\\.(.*))")
					}
				case configschema.NestingMap:
					readOnlyAttributes = append(readOnlyAttributes, parent+"\\."+key)
				default:
					readOnlyAttributes = append(readOnlyAttributes, parent+"\\."+key+"$")
				}
			}
		}
		if fieldCount == len(v.Attributes) && fieldCount > 0 && len(v.BlockTypes) == 0 {
			readOnlyAttributes = append(readOnlyAttributes, "^"+k)
		}
	}
	return readOnlyAttributes
}

// ForRefresh shares the configured transport but never transfers plugin
// ownership to the worker batch. The returned cleanup runs after all workers.
func (p *ProviderWrapper) ForRefresh(ctx context.Context) (*ProviderWrapper, func()) {
	client, finish := p.Provider.ForRefresh(ctx)
	return &ProviderWrapper{
		Provider: client, schema: p.GetSchema(), ctx: ctx,
		retryCount: p.retryCount, retrySleepMs: p.retrySleepMs, verbose: p.verbose,
	}, finish
}

// Wait paces slow reads and retries until the refresh batch is canceled.
func (p *ProviderWrapper) Wait(delay time.Duration) error {
	if p == nil || p.ctx == nil {
		time.Sleep(delay)
		return nil
	}
	select {
	case <-p.ctx.Done():
		return p.ctx.Err()
	case <-time.After(delay):
		return nil
	}
}

func (p *ProviderWrapper) Refresh(info *tfcompat.InstanceInfo, state *tfcompat.InstanceState) (*tfcompat.InstanceState, error) {
	if p.ctx != nil && p.ctx.Err() != nil {
		return nil, p.ctx.Err()
	}
	schema := p.GetSchema()
	if err := schema.Diagnostics.Err(); err != nil {
		return nil, fmt.Errorf("get provider schema: %w", err)
	}
	resourceSchema, ok := schema.ResourceTypes[info.Type]
	if !ok || resourceSchema.Block == nil {
		return nil, fmt.Errorf("missing schema for resource type %q", info.Type)
	}

	var value cty.Value
	prior, err := state.AttrsAsObjectValue(resourceSchema.Block.ImpliedType())
	if err != nil {
		if p.verbose {
			log.Printf("cannot prepare prior state for %q; trying import fallback", info.Type)
		}
		err = fmt.Errorf("prepare prior state: %w", err)
	} else {
		value, err = p.readPriorState(info.Type, func() providerproto.ReadResourceResponse {
			return p.Provider.ReadResource(providerproto.ReadResourceRequest{TypeName: info.Type, PriorState: prior, Timeout: 5 * time.Minute})
		})
		if err != nil && terminalReadError(err) {
			return nil, fmt.Errorf("read %s: %w", info.Type, err)
		}
	}

	imported := err != nil
	if imported {
		if p.ctx != nil && p.ctx.Err() != nil {
			return nil, p.ctx.Err()
		}
		verified, importErr := p.importResourceState(info.Type, state)
		if importErr != nil {
			return nil, fmt.Errorf("refresh %s: %w; import fallback failed: %w", info.Type, err, importErr)
		}
		value = verified
	}

	next := tfcompat.NewInstanceStateShimmedFromValue(value, int(resourceSchema.Version))
	preserveKubernetesManifestID(info.Type, next, state)
	preservePriorStateID(next, state)
	if imported {
		populateKubernetesManifestFromObject(info.Type, next)
	}
	return next, nil
}

func terminalReadError(err error) bool {
	switch status.Code(err) {
	case codes.Unauthenticated, codes.PermissionDenied, codes.Canceled:
		return true
	}
	return importreport.ClassifyError(err) == importreport.CategoryAuth
}

// Positive retry counts have historically been total attempts. Even with
// retries disabled the provider must read the discovery seed once.
func (p *ProviderWrapper) readPriorState(resourceType string, read func() providerproto.ReadResourceResponse) (cty.Value, error) {
	attempts := max(1, p.retryCount)
	delay := time.Duration(max(0, p.retrySleepMs)) * time.Millisecond
	for attempt := 1; ; attempt++ {
		resp := read()
		value, err := checkedRead(resp)
		if err == nil || terminalReadError(err) {
			return value, err
		}

		retry := attempt < attempts && resp.Diagnostics.HasErrors()
		if p.verbose {
			// Provider diagnostics can contain IDs, credentials and state. Only
			// report the error category and the action we are about to take.
			category := importreport.ClassifyError(err)
			if retry {
				log.Printf("provider read %q failed (attempt %d/%d, category=%s); retrying in %s", resourceType, attempt, attempts, category, delay)
			} else {
				log.Printf("provider read %q failed (attempt %d/%d, category=%s); trying import fallback", resourceType, attempt, attempts, category)
			}
		}
		if !retry {
			return cty.NilVal, err
		}
		if err := p.Wait(delay); err != nil {
			return cty.NilVal, err
		}
	}
}

func checkedRead(resp providerproto.ReadResourceResponse) (cty.Value, error) {
	if err := resp.Diagnostics.Err(); err != nil {
		return cty.NilVal, err
	}
	if resp.NewState.IsNull() {
		return cty.NilVal, errors.New("provider read returned null state")
	}
	if !resp.NewState.IsWhollyKnown() {
		return cty.NilVal, errors.New("provider read returned unknown values")
	}
	return resp.NewState, nil
}

func (p *ProviderWrapper) importResourceState(resourceType string, state *tfcompat.InstanceState) (cty.Value, error) {
	id := ""
	if state != nil {
		id = state.ID
		if metaImportID, ok := state.Meta["import_id"].(string); ok && metaImportID != "" {
			id = metaImportID
		}
	}
	resp := p.Provider.ImportResourceState(providerproto.ImportResourceStateRequest{TypeName: resourceType, ID: id})
	if err := resp.Diagnostics.Err(); err != nil {
		return cty.NilVal, err
	}
	if n := len(resp.ImportedResources); n != 1 {
		return cty.NilVal, fmt.Errorf("import returned %d resources, expected exactly one", n)
	}
	seed := resp.ImportedResources[0]
	if seed.TypeName != resourceType {
		return cty.NilVal, fmt.Errorf("import returned type %q, expected %q", seed.TypeName, resourceType)
	}
	if seed.State.IsNull() {
		return cty.NilVal, errors.New("import returned null state")
	}
	if !seed.State.IsWhollyKnown() {
		return cty.NilVal, errors.New("import returned unknown values")
	}

	// An importer may only translate the import ID into a read key. Verify
	// existence once without recursing through Refresh or flattening the seed.
	value, err := checkedRead(p.Provider.ReadResource(providerproto.ReadResourceRequest{
		TypeName:   resourceType,
		PriorState: seed.State,
		Private:    seed.Private,
		Timeout:    5 * time.Minute,
	}))
	if err != nil {
		return cty.NilVal, fmt.Errorf("read imported resource: %w", err)
	}
	return value, nil
}

func preserveKubernetesManifestID(resourceType string, next *tfcompat.InstanceState, previous *tfcompat.InstanceState) {
	if resourceType != kubernetesManifestResourceType || next == nil || next.ID != "" || previous == nil {
		return
	}
	next.ID = previous.ID
}

func preservePriorStateID(next *tfcompat.InstanceState, previous *tfcompat.InstanceState) {
	if next == nil || next.ID != "" || previous == nil || previous.ID == "" || previous.Meta == nil {
		return
	}
	preserveID, _ := previous.Meta[tfcompat.MetaKeyPreserveIDAfterRefresh].(bool)
	if !preserveID {
		return
	}
	next.ID = previous.ID
}

func populateKubernetesManifestFromObject(resourceType string, state *tfcompat.InstanceState) {
	if resourceType != kubernetesManifestResourceType || state == nil || len(state.TypedAttributes) == 0 {
		return
	}

	attributes, err := typedjson.UnmarshalObject(state.TypedAttributes)
	if err != nil {
		return
	}

	object, ok := attributes["object"].(map[string]interface{})
	changed := false
	if !manifestHasValue(attributes["manifest"]) && ok && len(object) > 0 {
		attributes["manifest"] = kubernetesmanifest.ConfigFromObject(object)
		changed = true
	}

	if !changed {
		return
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

func (p *ProviderWrapper) initProvider(verbose bool) error {
	providerFilePath, err := getProviderFileName(p.providerName)
	if err != nil {
		return err
	}
	options := hclog.LoggerOptions{
		Name:   "plugin",
		Level:  hclog.Error,
		Output: os.Stdout,
	}
	if verbose {
		options.Level = hclog.Trace
	}
	logger := hclog.New(&options)
	p.client = plugin.NewClient(
		&plugin.ClientConfig{
			Cmd:              exec.Command(providerFilePath),
			HandshakeConfig:  providerproto.Handshake,
			VersionedPlugins: providerproto.VersionedPlugins,
			Managed:          true,
			Logger:           logger,
			AllowedProtocols: []plugin.Protocol{plugin.ProtocolGRPC},
			AutoMTLS:         true,
		})
	p.rpcClient, err = p.client.Client()
	if err != nil {
		return err
	}
	raw, err := p.rpcClient.Dispense(providerproto.ProviderPluginName)
	if err != nil {
		return err
	}

	p.Provider = raw.(*providerproto.GRPCProvider)

	return p.configureProvider()
}

func (p *ProviderWrapper) Restart() error {
	replacement := &ProviderWrapper{
		providerName: p.providerName,
		config:       p.config,
		retryCount:   p.retryCount,
		retrySleepMs: p.retrySleepMs,
		verbose:      p.verbose,
	}
	if err := replacement.initProvider(p.verbose); err != nil {
		replacement.Kill()
		return err
	}

	if p.client != nil {
		p.client.Kill()
	}
	p.Provider = replacement.Provider
	p.client = replacement.client
	p.rpcClient = replacement.rpcClient
	p.schema = replacement.schema
	return nil
}

func (p *ProviderWrapper) configureProvider() error {
	config, err := p.GetSchema().Provider.Block.CoerceValue(p.config)
	if err != nil {
		return err
	}
	configureResp := p.Provider.ConfigureProvider(providerproto.ConfigureProviderRequest{
		TerraformVersion: tfcompat.TerraformVersion,
		Config:           config,
	})
	if configureResp.Diagnostics.HasErrors() {
		return configureResp.Diagnostics.Err()
	}
	return nil
}

func getProviderFileName(providerName string) (string, error) {
	defaultDataDir := os.Getenv("TF_DATA_DIR")
	if defaultDataDir == "" {
		defaultDataDir = DefaultDataDir
	}
	registryDirs := []string{
		filepath.Join(defaultDataDir, "providers", "registry.terraform.io"),
		filepath.Join(os.Getenv("HOME"), ".terraform.d", "plugins", "registry.terraform.io"),
	}

	var lastErr error
	for _, registryDir := range registryDirs {
		providerFilePath, err := getProviderFileNameFromRegistryDir(registryDir, providerName)
		if err != nil {
			lastErr = errors.Join(lastErr, fmt.Errorf("search provider registry dir %q: %w", registryDir, err))
			continue
		}
		if providerFilePath != "" {
			return providerFilePath, nil
		}
	}
	return "", errors.Join(lastErr, fmt.Errorf("provider %q not found in Terraform registry dirs: %s", providerName, strings.Join(registryDirs, ", ")))
}

func getProviderFileNameFromRegistryDir(registryDir, providerName string) (string, error) {
	providerDirs, err := os.ReadDir(registryDir)
	if err != nil {
		return "", err
	}
	providerFilePath := ""
	for _, providerDir := range providerDirs {
		pluginPath := filepath.Join(registryDir, providerDir.Name(), providerName)
		dirs, err := os.ReadDir(pluginPath)
		if err != nil {
			continue
		}
		for _, versionDir := range dirs {
			if !versionDir.IsDir() {
				continue
			}
			fullPluginPath := filepath.Join(pluginPath, versionDir.Name(), runtime.GOOS+"_"+runtime.GOARCH)
			files, err := os.ReadDir(fullPluginPath)
			if err == nil {
				for _, file := range files {
					if strings.HasPrefix(file.Name(), "terraform-provider-"+providerName) {
						providerFilePath = filepath.Join(fullPluginPath, file.Name())
					}
				}
			}
		}
	}
	return providerFilePath, nil
}

func GetProviderVersion(providerName string) string {
	providerFilePath, err := getProviderFileName(providerName)
	if err != nil {
		log.Println("Can't find provider file path. Ensure that you are following https://www.terraform.io/docs/configuration/providers.html#third-party-plugins.")
		return ""
	}
	t := strings.Split(providerFilePath, string(os.PathSeparator))
	providerFileName := t[len(t)-1]
	providerFileNameParts := strings.Split(providerFileName, "_")
	if len(providerFileNameParts) < 2 {
		log.Println("Can't find provider version. Ensure that you are following https://www.terraform.io/docs/configuration/providers.html#plugin-names-and-versions.")
		return ""
	}
	providerVersion := providerFileNameParts[1]
	return "~> " + strings.TrimPrefix(providerVersion, "v")
}
