// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"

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
		for k, v := range r.Outputs {
			tfstate.Outputs[k] = TfOutputV4{
				Value:     v.Value,
				Type:      outputType(v.Type, v.Value),
				Sensitive: v.Sensitive,
			}
		}
		if i == 0 || provider != r.Provider {
			provider = r.Provider
			address = ProviderConfigAddress(provider)
		}
		instances[i] = newTfInstance(*r)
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

func newTfInstance(resource Resource) TfInstanceV4 {
	instance := TfInstanceV4{
		SchemaVersion: schemaVersion(resource.InstanceState.Meta),
		Private:       resource.InstanceState.Private,
	}
	if identity := resource.InstanceState.Identity; identity != nil {
		instance.IdentitySchemaVersion = &identity.Version
		instance.Identity = &identity.Data
	}
	if len(resource.InstanceState.TypedAttributes) > 0 {
		emptySensitiveAttributes := []interface{}{}
		instance.Attributes = resource.InstanceState.TypedAttributes
		instance.SensitiveAttributes = &emptySensitiveAttributes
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
	state := NewTfState(resources)
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(state); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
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

func RefreshResources(resources []*Resource, provider *providerwrapper.ProviderWrapper, slowProcessingResources [][]*Resource, panickedIDs *sync.Map, authAbort *atomic.Bool) ([]*Resource, error) {
	// A slow group is a serial lane, not an extra worker. Dispatch it as a
	// single job to keep related reads ordered under the same global budget.
	const maxWorkers = 15
	workers := min(maxWorkers, len(resources)+len(slowProcessingResources))
	jobs := make(chan []*Resource, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for group := range jobs {
				for _, r := range group {
					refreshOne(r, provider, panickedIDs, authAbort)
				}
			}
		})
	}
	// Interleave lanes so regular reads can start even when the slow
	// groups alone would fill every worker.
	for i := range max(len(resources), len(slowProcessingResources)) {
		if i < len(resources) {
			jobs <- resources[i : i+1]
		}
		if i < len(slowProcessingResources) {
			jobs <- slowProcessingResources[i]
		}
	}
	close(jobs)
	wg.Wait()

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

	var panickedIDs sync.Map
	var authAbort atomic.Bool
	// Discovery can expire the session after earlier services queued work.
	authAbort.Store(sessionKey != "" && report.IsAuthFailed(sessionKey))
	refreshedResources, err := RefreshResources(regularResources, providerWrapper, spResourcesList, &panickedIDs, &authAbort)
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
		errMsg := ""
		if _, wasPanic := panickedIDs.Load(r.InstanceInfo.Id); wasPanic {
			status = importreport.StatusPanic
			category = importreport.CategoryPanic
		} else if errors.Is(r.RefreshError, errAuthAborted) {
			status = importreport.StatusSkipped
			category = importreport.CategoryAuth
			errMsg = r.RefreshError.Error()
		} else if r.RefreshError != nil {
			category = importreport.ClassifyError(r.RefreshError)
			errMsg = r.RefreshError.Error()
			if category == importreport.CategoryAuth && sessionKey != "" {
				report.SetAuthFailed(sessionKey)
			}
		}
		report.Add(importreport.ResourceEvent{
			Service:      service,
			ResourceType: r.InstanceInfo.Type,
			ResourceID:   r.InstanceInfo.Id,
			Status:       status,
			Category:     category,
			Error:        errMsg,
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

func refreshOne(r *Resource, provider *providerwrapper.ProviderWrapper, panickedIDs *sync.Map, authAbort *atomic.Bool) {
	defer func() {
		if rec := recover(); rec != nil {
			buf := make([]byte, 4096)
			n := runtime.Stack(buf, false)
			id := "<unknown>"
			if r != nil && r.InstanceInfo != nil {
				id = r.InstanceInfo.Id
				panickedIDs.Store(id, true)
			}
			log.Printf("PANIC: Refresh failed for resource %s: %v\n%s",
				id, rec, buf[:n])
			if r != nil {
				r.InstanceState = nil
			}
		}
	}()
	if authAbort.Load() {
		r.InstanceState = nil
		r.RefreshError = errAuthAborted
		return
	}
	log.Println("Refreshing state...", r.InstanceInfo.Id)
	r.Refresh(provider)
	if r.RefreshError == nil {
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
	return resourceIdentity{r.Provider, r.InstanceInfo.Type, r.InstanceState.ID}, true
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
