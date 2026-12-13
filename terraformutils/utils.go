// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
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
	SchemaVersion       uint64            `json:"schema_version"`
	Attributes          json.RawMessage   `json:"attributes,omitempty"`
	AttributesFlat      map[string]string `json:"attributes_flat,omitempty"`
	SensitiveAttributes *[]interface{}    `json:"sensitive_attributes,omitempty"`
}

func NewTfState(resources []Resource) *TfStateV4 {
	tfstate := &TfStateV4{
		Version:          4,
		TerraformVersion: tfStateTerraformVersion,
		Serial:           1,
		Lineage:          "",
		Outputs:          map[string]TfOutputV4{},
		Resources:        []TfResourceV4{},
	}
	for _, r := range resources {
		for k, v := range r.Outputs {
			tfstate.Outputs[k] = TfOutputV4{
				Value:     v.Value,
				Type:      outputType(v.Type, v.Value),
				Sensitive: v.Sensitive,
			}
		}
	}
	for _, resource := range resources {
		instance := newTfInstance(resource)

		tfstate.Resources = append(tfstate.Resources, TfResourceV4{
			Mode:      "managed",
			Type:      resource.InstanceInfo.Type,
			Name:      resource.ResourceName,
			Provider:  ProviderConfigAddress(resource.Provider),
			Instances: []TfInstanceV4{instance},
		})
	}
	sort.Slice(tfstate.Resources, func(i, j int) bool {
		left := tfstate.Resources[i].Type + "." + tfstate.Resources[i].Name
		right := tfstate.Resources[j].Type + "." + tfstate.Resources[j].Name
		return left < right
	})
	return tfstate
}

func newTfInstance(resource Resource) TfInstanceV4 {
	instance := TfInstanceV4{
		SchemaVersion: schemaVersion(resource.InstanceState.Meta),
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
	refreshedResources := []*Resource{}
	input := make(chan *Resource, len(resources))
	var wg sync.WaitGroup
	poolSize := 15
	for i := range resources {
		wg.Add(1)
		input <- resources[i]
	}
	close(input)

	for i := 0; i < poolSize; i++ {
		go RefreshResourceWorker(input, &wg, provider, panickedIDs, authAbort)
	}

	spInputs := []chan *Resource{}
	for i, resourceGroup := range slowProcessingResources {
		spInputs = append(spInputs, make(chan *Resource, len(resourceGroup)))
		for j := range resourceGroup {
			spInputs[i] <- resourceGroup[j]
		}
		close(spInputs[i])
	}

	for i := 0; i < len(spInputs); i++ {
		wg.Add(len(slowProcessingResources[i]))
		go RefreshResourceWorker(spInputs[i], &wg, provider, panickedIDs, authAbort)
	}

	wg.Wait()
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
	allResources := providersMapping.ShuffleResources()
	slowProcessingResources := make(map[ProviderGenerator][]*Resource)
	regularResources := []*Resource{}
	for i := range allResources {
		resource := allResources[i]
		if resource.SlowQueryRequired {
			provider := providersMapping.MatchProvider(resource)
			if slowProcessingResources[provider] == nil {
				slowProcessingResources[provider] = []*Resource{}
			}
			slowProcessingResources[provider] = append(slowProcessingResources[provider], resource)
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
		service := providersMapping.GetServiceForResource(r)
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

	providersMapping.SetResources(refreshedResources)
	return nil
}

func RefreshResourceWorker(input chan *Resource, wg *sync.WaitGroup, provider *providerwrapper.ProviderWrapper, panickedIDs *sync.Map, authAbort *atomic.Bool) {
	for r := range input {
		func() {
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
				wg.Done()
			}()
			if authAbort.Load() {
				r.InstanceState = nil
				r.RefreshError = errAuthAborted
				return
			}
			log.Println("Refreshing state...", r.InstanceInfo.Id)
			r.Refresh(provider)
			if r.RefreshError != nil && importreport.ClassifyError(r.RefreshError) == importreport.CategoryAuth {
				authAbort.Store(true)
			}
		}()
	}
}

func IgnoreKeys(resourcesTypes []string, p *providerwrapper.ProviderWrapper) map[string][]string {
	readOnlyAttributes, err := p.GetReadOnlyAttributes(resourcesTypes)
	if err != nil {
		log.Println("plugin error 2:", err)
		return map[string][]string{}
	}
	return readOnlyAttributes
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
	var newListOfResources []Resource
	for _, resource := range s.Resources {
		allPredicatesTrue := true
		for _, filter := range s.Filter {
			if filter.isInitial() == isInitial {
				allPredicatesTrue = allPredicatesTrue && filter.Filter(resource)
			}
		}
		if allPredicatesTrue && !ContainsResource(newListOfResources, resource) {
			newListOfResources = append(newListOfResources, resource)
		}
	}
	s.Resources = newListOfResources
}

func ContainsResource(s []Resource, e Resource) bool {
	for _, a := range s {
		if sameTerraformAddress(a, e) || sameResourceIdentity(a, e) {
			return true
		}
	}
	return false
}

func sameTerraformAddress(left, right Resource) bool {
	return left.InstanceInfo != nil && right.InstanceInfo != nil &&
		left.InstanceInfo.Id != "" && left.InstanceInfo.Id == right.InstanceInfo.Id
}

func sameResourceIdentity(left, right Resource) bool {
	if left.InstanceInfo == nil || left.InstanceState == nil || right.InstanceInfo == nil || right.InstanceState == nil {
		return false
	}
	if left.InstanceState.ID == "" || right.InstanceState.ID == "" {
		return false
	}
	return left.Provider == right.Provider &&
		left.InstanceInfo.Type == right.InstanceInfo.Type &&
		left.InstanceState.ID == right.InstanceState.ID
}
