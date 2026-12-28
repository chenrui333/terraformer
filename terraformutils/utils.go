// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/chenrui333/terraformer/internal/sorting"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	ctyjson "github.com/zclconf/go-cty/cty/json"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var errAuthAborted = errors.New("skipped due to auth failure in this session")

type BaseResource struct {
	Tags map[string]string `json:"tags,omitempty"`
}

const tfStateTerraformVersion = "1.9.0"

type TfStateV4 struct {
	Version          int                   `json:"version"`
	TerraformVersion string                `json:"terraform_version"`
	Serial           int                   `json:"serial"`
	Lineage          string                `json:"lineage"`
	Outputs          map[string]TfOutputV4 `json:"outputs"`
	Resources        []TfResourceV4        `json:"resources"`
}

type TfOutputV4 struct {
	Value     interface{} `json:"value"`
	Type      interface{} `json:"type"`
	Sensitive bool        `json:"sensitive,omitempty"`
}

type TfResourceV4 struct {
	Mode      string         `json:"mode"`
	Type      string         `json:"type"`
	Name      string         `json:"name"`
	Provider  string         `json:"provider"`
	Instances []TfInstanceV4 `json:"instances"`
}

type TfInstanceV4 struct {
	SchemaVersion         uint64                   `json:"schema_version"`
	Attributes            json.RawMessage          `json:"attributes,omitempty"`
	AttributesFlat        map[string]string        `json:"attributes_flat,omitempty"`
	SensitiveAttributes   *[]interface{}           `json:"sensitive_attributes,omitempty"`
	Private               []byte                   `json:"private,omitempty"`
	IdentitySchemaVersion *uint64                  `json:"identity_schema_version,omitempty"`
	Identity              *ctyjson.SimpleJSONValue `json:"identity,omitempty"`
}

func NewTfState(resources []Resource) *TfStateV4 {
	tfstate := &TfStateV4{
		Version:          4,
		TerraformVersion: tfStateTerraformVersion,
		Serial:           1,
		Lineage:          "",
		Outputs:          map[string]TfOutputV4{},
		Resources:        make([]TfResourceV4, len(resources)),
	}
	instances := make([]TfInstanceV4, len(resources))
	var provider, address string
	for i := range resources {
		r := &resources[i]
		for _, v := range r.Outputs {
			tfstate.Outputs[v.Name] = TfOutputV4{
				Value:     v.Value,
				Type:      outputType(v.Type, v.Value),
				Sensitive: v.Sensitive,
			}
		}
		if i == 0 || provider != r.Provider {
			provider = r.Provider
			address = ProviderConfigAddress(provider)
		}
		instances[i] = newTfInstance(r, nil)
		tfstate.Resources[i] = TfResourceV4{
			Mode:     "managed",
			Type:     r.InstanceInfo.Type,
			Name:     r.ResourceName,
			Provider: address,
			// Cap each view so appending an instance can't overwrite its neighbor.
			Instances: instances[i : i+1 : i+1],
		}
	}
	sort.Slice(tfstate.Resources, func(i, j int) bool {
		left, right := &tfstate.Resources[i], &tfstate.Resources[j]
		if left.Type != right.Type {
			return left.Type < right.Type
		}
		return left.Name < right.Name
	})
	return tfstate
}

func newTfInstance(resource *Resource, emptySensitiveAttributes *[]any) TfInstanceV4 {
	instance := TfInstanceV4{
		SchemaVersion: schemaVersion(resource.InstanceState.Meta),
		Private:       resource.InstanceState.Private,
	}
	if identity := resource.InstanceState.Identity; identity != nil {
		instance.IdentitySchemaVersion = &identity.Version
		instance.Identity = &identity.Data
	}
	if len(resource.InstanceState.TypedAttributes) > 0 {
		if paths := resource.InstanceState.SensitivePaths; len(paths) != 0 {
			sensitive := make([]any, len(paths))
			for i, path := range paths {
				sensitive[i] = path
			}
			emptySensitiveAttributes = &sensitive
		} else if emptySensitiveAttributes == nil {
			// Materialized instances must be independently mutable.
			emptySensitiveAttributes = &[]any{}
		}
		instance.Attributes = resource.InstanceState.TypedAttributes
		instance.SensitiveAttributes = emptySensitiveAttributes
		return instance
	}

	attributes := map[string]string{}
	for k, v := range resource.InstanceState.Attributes {
		attributes[k] = v
	}
	if _, ok := attributes["id"]; !ok && resource.InstanceState.ID != "" {
		attributes["id"] = resource.InstanceState.ID
	}
	instance.AttributesFlat = attributes
	return instance
}

func PrintTfState(resources []Resource) ([]byte, error) {
	data, err := json.MarshalIndent(NewTfState(resources), "", "  ")
	if err != nil {
		return nil, err
	}
	// Preserve the encoder's final newline for byte-stable replay.
	return append(data, '\n'), nil
}

// WriteTfState preserves the V4 JSON encoder's ordering, indentation and final
// newline. Only the sort indexes and one encoded entry need to be resident.
func WriteTfState(ctx context.Context, dst io.Writer, resources []Resource) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rows := make([]*Resource, len(resources))
	outputCount := 0
	for i := range resources {
		rows[i] = &resources[i]
		outputCount += len(resources[i].Outputs)
	}
	// Keep only references until encoding. The last of any duplicate names in
	// input order wins, so list them before sorting the rows by address.
	outputs := make([]*Output, 0, outputCount)
	for _, r := range rows {
		for i := range r.Outputs {
			outputs = append(outputs, &r.Outputs[i])
		}
	}
	sorting.StableFunc(outputs, func(a, b *Output) int { return strings.Compare(b.Name, a.Name) })
	slices.Reverse(outputs)
	outputs = slices.CompactFunc(outputs, func(a, b *Output) bool { return a.Name == b.Name })
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].InstanceInfo.Type != rows[j].InstanceInfo.Type {
			return rows[i].InstanceInfo.Type < rows[j].InstanceInfo.Type
		}
		return rows[i].ResourceName < rows[j].ResourceName
	})

	// bufio retains the first write error through Flush. Use a single encoder
	// for both sections and replace its trailing newline with the delimiter.
	out := bufio.NewWriterSize(dst, 32<<10)
	var entry bytes.Buffer
	encoder := json.NewEncoder(&entry)
	encoder.SetIndent("    ", "  ")
	writeEntry := func(i int, key []byte, value any) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry.Reset()
		if err := encoder.Encode(value); err != nil {
			return err
		}
		if i != 0 {
			_ = out.WriteByte(',')
		}
		_, _ = out.WriteString("\n    ")
		if key != nil {
			_, _ = out.Write(key)
			_, _ = out.WriteString(": ")
		}
		_, err := out.Write(entry.Bytes()[:entry.Len()-1])
		return err
	}
	_, _ = out.WriteString("{\n  \"version\": 4,\n  \"terraform_version\": \"" + tfStateTerraformVersion + "\",\n  \"serial\": 1,\n  \"lineage\": \"\",\n  \"outputs\": {")
	var output TfOutputV4
	var key bytes.Buffer
	names := json.NewEncoder(&key)
	for i, v := range outputs {
		key.Reset()
		if err := names.Encode(v.Name); err != nil {
			return err
		}
		output = TfOutputV4{Value: v.Value, Type: outputType(v.Type, v.Value), Sensitive: v.Sensitive}
		if err := writeEntry(i, key.Bytes()[:key.Len()-1], &output); err != nil {
			return err
		}
	}
	if len(outputs) != 0 {
		_, _ = out.WriteString("\n  ")
	}
	_, _ = out.WriteString("},\n  \"resources\": [")
	row := TfResourceV4{Mode: "managed", Instances: make([]TfInstanceV4, 1)}
	emptySensitiveAttributes := []any{}
	var provider string
	for i, r := range rows {
		if i == 0 || provider != r.Provider {
			provider = r.Provider
			row.Provider = ProviderConfigAddress(provider)
		}
		row.Type, row.Name = r.InstanceInfo.Type, r.ResourceName
		row.Instances[0] = newTfInstance(r, &emptySensitiveAttributes)
		if err := writeEntry(i, nil, &row); err != nil {
			return err
		}
	}
	if len(rows) != 0 {
		_, _ = out.WriteString("\n  ")
	}
	_, _ = out.WriteString("]\n}\n")
	return out.Flush()
}

func outputType(typeName string, value interface{}) interface{} {
	if typeName != "" {
		return typeName
	}
	switch value.(type) {
	case bool:
		return "bool"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		return "number"
	default:
		return "string"
	}
}

func schemaVersion(meta map[string]interface{}) uint64 {
	version, ok := meta["schema_version"]
	if !ok {
		return 0
	}
	switch v := version.(type) {
	case json.Number:
		n, err := strconv.ParseUint(v.String(), 10, 64)
		if err != nil {
			return 0
		}
		return n
	case int:
		if v < 0 {
			return 0
		}
		return uint64(v)
	case int64:
		if v < 0 {
			return 0
		}
		return uint64(v)
	case uint64:
		return v
	case float64:
		if v < 0 {
			return 0
		}
		return uint64(v)
	default:
		return 0
	}
}

func RefreshResources(resources []*Resource, provider *providerwrapper.ProviderWrapper, slowProcessingResources [][]*Resource, panicked *sync.Map, authAbort *atomic.Bool) ([]*Resource, error) {
	// A slow group is a serial lane, not an extra worker. Dispatch it as a
	// single job to keep related reads ordered under the same global budget.
	const maxWorkers = 15
	workers := min(maxWorkers, len(resources)+len(slowProcessingResources))
	// A canceled command must not drain a large discovery backlog. Auth
	// aborts are different: account for every skipped resource in the report.
	interrupted := func() error {
		// After a crash, too, each resource needs a row in the report.
		if !authAbort.Load() && provider != nil && !provider.Crashed() {
			if err := provider.Wait(0); err != nil && !authAbort.Load() && !provider.Crashed() {
				return err
			}
		}
		return nil
	}
	jobs := make(chan []*Resource, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for group := range jobs {
				for _, r := range group {
					if interrupted() != nil {
						break
					}
					refreshOne(r, provider, panicked, authAbort)
				}
			}
		})
	}
	// Interleave lanes so regular reads can start even when the slow
	// groups alone would fill every worker.
	for i := range max(len(resources), len(slowProcessingResources)) {
		if interrupted() != nil {
			break
		}
		if i < len(resources) {
			jobs <- resources[i : i+1]
		}
		if i < len(slowProcessingResources) {
			jobs <- slowProcessingResources[i]
		}
	}
	close(jobs)
	wg.Wait()
	if err := interrupted(); err != nil {
		return nil, err
	}

	refreshedResources := make([]*Resource, 0, len(resources))
	for _, r := range resources {
		if r.InstanceState != nil && r.InstanceState.ID != "" {
			refreshedResources = append(refreshedResources, r)
		} else {
			log.Printf("ERROR: Unable to refresh resource %s", r.ResourceName)
		}
	}

	for _, resourceGroup := range slowProcessingResources {
		for i := range resourceGroup {
			r := resourceGroup[i]
			if r.InstanceState != nil && r.InstanceState.ID != "" {
				refreshedResources = append(refreshedResources, r)
			} else {
				log.Printf("ERROR: Unable to refresh resource %s", r.ResourceName)
			}
		}
	}
	return refreshedResources, nil
}

func RefreshResourcesByProvider(providersMapping *ProvidersMapping, providerWrapper *providerwrapper.ProviderWrapper, report *importreport.Report, sessionKey string) error {
	allResources, owners := providersMapping.refreshBatch()
	slowProcessingResources := make(map[string][]*Resource)
	regularResources := []*Resource{}
	for i := range allResources {
		resource := allResources[i]
		if resource.SlowQueryRequired {
			service := owners[resource]
			slowProcessingResources[service] = append(slowProcessingResources[service], resource)
		} else {
			regularResources = append(regularResources, resource)
		}
	}

	var spResourcesList [][]*Resource
	for p := range slowProcessingResources {
		spResourcesList = append(spResourcesList, slowProcessingResources[p])
	}

	totalResources := len(regularResources)
	for _, sp := range spResourcesList {
		totalResources += len(sp)
	}

	var panicked sync.Map
	var authAbort atomic.Bool
	// Discovery can expire the session after earlier services queued work.
	authAbort.Store(sessionKey != "" && report.IsAuthFailed(sessionKey))
	refreshedResources, err := RefreshResources(regularResources, providerWrapper, spResourcesList, &panicked, &authAbort)
	if err != nil {
		return err
	}

	// Feed resource failure outcomes into the report (successes counted after conversion)
	refreshedSet := make(map[*Resource]bool, len(refreshedResources))
	for _, r := range refreshedResources {
		refreshedSet[r] = true
	}
	for _, r := range allResources {
		if refreshedSet[r] {
			continue
		}
		if r == nil || r.InstanceInfo == nil {
			continue
		}
		service := owners[r]
		if service == "" {
			service = r.InstanceInfo.Type
		}
		status := importreport.StatusFailed
		category := importreport.CategoryAPI
		reason := importreport.ReasonProviderError
		errMsg := ""
		if _, wasPanic := panicked.Load(r); wasPanic {
			status = importreport.StatusPanic
			category = importreport.CategoryPanic
			reason = importreport.ReasonInternal
		} else if errors.Is(r.RefreshError, errAuthAborted) {
			status = importreport.StatusSkipped
			category = importreport.CategoryAuth
			reason = importreport.ReasonAuthentication
			errMsg = r.RefreshError.Error()
		} else if r.RefreshError != nil {
			category = importreport.ClassifyError(r.RefreshError)
			reason = importreport.ReasonFor(r.RefreshError, importreport.ReasonProviderError)
			errMsg = r.RefreshError.Error()
			if category == importreport.CategoryAuth && sessionKey != "" {
				report.SetAuthFailed(sessionKey)
			}
		}
		report.Add(importreport.ResourceEvent{
			Service:      service,
			ResourceType: r.InstanceInfo.Type,
			ResourceID:   r.InstanceInfo.Id,
			Object:       r.InstanceInfo,
			Status:       status,
			Category:     category,
			Error:        errMsg,
			Reason:       reason,
		})
	}

	failedCount := totalResources - len(refreshedResources)
	if failedCount > 0 {
		log.Printf("Refresh complete: %d resources refreshed, %d failed/skipped",
			len(refreshedResources), failedCount)
	}

	providersMapping.retain(refreshedSet)
	return nil
}

func pluginStopped(text string) error {
	return importreport.WithReason(importreport.ReasonProviderError, importreport.ProviderFailure("resource refresh", importreport.Guidance(text)))
}

func refreshOne(r *Resource, provider *providerwrapper.ProviderWrapper, panicked *sync.Map, authAbort *atomic.Bool) {
	defer func() {
		if rec := recover(); rec != nil {
			id := "<unknown>"
			if r != nil && r.InstanceInfo != nil {
				id = r.InstanceInfo.Id
			}
			log.Printf("PANIC: Refresh failed for resource %s (provider details withheld)", id)
			if r != nil {
				panicked.Store(r, true)
				r.InstanceState = nil
			}
		}
	}()
	if authAbort.Load() {
		r.InstanceState = nil
		r.RefreshError = errAuthAborted
		return
	}
	if provider.Crashed() {
		r.InstanceState = nil
		r.RefreshError = pluginStopped("not read, because the provider plugin stopped")
		return
	}
	log.Println("Refreshing state...", r.InstanceInfo.Id)
	r.Refresh(provider)
	if r.RefreshError == nil {
		return
	}
	if provider.Crashed() {
		r.RefreshError = pluginStopped("the provider plugin stopped during this read; it can have a bug")
		return
	}
	if importreport.ClassifyError(r.RefreshError) == importreport.CategoryAuth {
		if authAbort.CompareAndSwap(false, true) {
			provider.CancelRefresh()
		}
	} else if authAbort.Load() && (errors.Is(r.RefreshError, context.Canceled) || status.Code(r.RefreshError) == codes.Canceled) {
		r.RefreshError = errAuthAborted
	}
}

func ParseFilterValues(value string) ([]string, error) {
	var values []string

	wrapped := false
	var valueBuffer []byte
	for i := 0; i < len(value); i++ {
		if value[i] == '\'' {
			wrapped = !wrapped
			continue
		} else if value[i] == ':' {
			if wrapped {
				valueBuffer = append(valueBuffer, value[i])
				continue
			}
			if len(valueBuffer) == 0 {
				continue
			}
			values = append(values, string(valueBuffer))
			valueBuffer = []byte{}
			continue
		}
		valueBuffer = append(valueBuffer, value[i])
	}
	if wrapped {
		return nil, errors.New("unbalanced single quote")
	}
	if len(valueBuffer) > 0 {
		values = append(values, string(valueBuffer))
	}

	return values, nil
}

func FilterCleanup(s *Service, isInitial bool) {
	if len(s.Filter) == 0 {
		return
	}
	// Deduplicate by remote identity only. Two different objects can share a
	// sanitized name; publication must see both to diagnose that conflict.
	s.Resources = slices.DeleteFunc(s.Resources, func(r Resource) bool {
		for _, filter := range s.Filter {
			if filter.isInitial() == isInitial && !filter.Filter(r) {
				return true
			}
		}
		return false
	})
	if len(s.Resources) < 2 {
		return
	}
	seen := make(map[resourceIdentity]struct{}, len(s.Resources))
	s.Resources = slices.DeleteFunc(s.Resources, func(r Resource) bool {
		key, ok := identityOf(&r)
		if !ok {
			return false
		}
		if _, exists := seen[key]; exists {
			return true
		}
		seen[key] = struct{}{}
		return false
	})
}

type resourceIdentity struct {
	provider, resourceType, id string
}

func identityOf(r *Resource) (resourceIdentity, bool) {
	if r.InstanceInfo == nil || r.InstanceState == nil || r.InstanceState.ID == "" {
		return resourceIdentity{}, false
	}
	id := r.InstanceState.ID
	// Some provider IDs are unique only below a parent. The import ID then
	// names the parent, too. No ID contains a NUL byte.
	if importID, _ := r.InstanceState.Meta["import_id"].(string); importID != "" {
		id += "\x00" + importID
	}
	return resourceIdentity{r.Provider, r.InstanceInfo.Type, id}, true
}

func ContainsResource(s []Resource, e Resource) bool {
	key, ok := identityOf(&e)
	if !ok {
		return false
	}
	for i := range s {
		if other, exists := identityOf(&s[i]); exists && other == key {
			return true
		}
	}
	return false
}
