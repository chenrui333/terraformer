// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
)

type ServiceGenerator interface {
	InitResources() error
	GetResources() []Resource
	SetResources(resources []Resource)
	ParseFilter(rawFilter string) ([]ResourceFilter, error)
	ParseFilters(rawFilters []string) error
	// GetFilters returns the parsed filters. Facades must forward it.
	GetFilters() []ResourceFilter
	PostConvertHook() error
	GetArgs() map[string]interface{}
	SetArgs(args map[string]interface{})
	SetName(name string)
	SetVerbose(bool)
	SetProviderName(name string)
	GetProviderName() string
	GetName() string
	InitialCleanup()
	PostRefreshCleanup()
	// ApplyCredentialRules drops or clears refreshed resources that hold a
	// credential. Facades must forward it to the wrapped service.
	ApplyCredentialRules() error
	// CollectSkips selects the collector for SkipResource and its siblings.
	// Facades must forward it to the wrapped service.
	CollectSkips(*importreport.Skips)
}

type Service struct {
	Name         string
	Resources    []Resource
	ProviderName string
	Args         map[string]interface{}
	Filter       []ResourceFilter
	Verbose      bool
	// A pointer, because some generators pass themselves by value.
	skips *importreport.Skips
}

func ConfigureService(service ServiceGenerator, name string, verbose bool, providerName string) {
	service.SetName(name)
	service.SetVerbose(verbose)
	service.SetProviderName(providerName)
}

func (s *Service) SetProviderName(providerName string) {
	s.ProviderName = providerName
}

func (s *Service) GetProviderName() string {
	return s.ProviderName
}

func (s *Service) SetVerbose(verbose bool) {
	s.Verbose = verbose
}

func ParseFilters(rawFilters []string) ([]ResourceFilter, error) {
	filters := make([]ResourceFilter, 0, len(rawFilters))
	for _, rawFilter := range rawFilters {
		parsed, err := ParseFilter(rawFilter)
		if err != nil {
			return nil, err
		}
		filters = append(filters, parsed...)
	}
	return filters, nil
}

func ParseFilter(rawFilter string) ([]ResourceFilter, error) {
	if rawFilter == "" {
		return nil, invalidFilter(rawFilter, "filter is empty")
	}
	if _, err := ParseFilterValues(rawFilter); err != nil {
		return nil, invalidFilter(rawFilter, err.Error())
	}

	parts := strings.Split(rawFilter, ";")
	switch len(parts) {
	case 1:
		if strings.HasPrefix(rawFilter, "Name=") {
			fieldPath, err := parseFilterComponent(parts[0], "Name")
			if err != nil {
				return nil, invalidFilter(rawFilter, err.Error())
			}
			return []ResourceFilter{{FieldPath: fieldPath}}, nil
		}

		simple := strings.SplitN(rawFilter, "=", 2)
		if len(simple) != 2 {
			return nil, invalidFilter(rawFilter, "expected service=value")
		}
		serviceName, rawValues := simple[0], simple[1]
		if strings.TrimSpace(serviceName) == "" {
			return nil, invalidFilter(rawFilter, "service name is empty")
		}
		if serviceName == "Type" || serviceName == "Value" {
			return nil, invalidFilter(rawFilter, "expected service=value or a complete named filter")
		}
		values, err := ParseFilterValues(rawValues)
		if err != nil {
			return nil, invalidFilter(rawFilter, err.Error())
		}
		if len(values) == 0 {
			return nil, invalidFilter(rawFilter, "filter value is empty")
		}
		return []ResourceFilter{{ServiceName: serviceName, FieldPath: "id", AcceptableValues: values}}, nil
	case 2:
		fieldPath, err := parseFilterComponent(parts[0], "Name")
		if err != nil {
			return nil, invalidFilter(rawFilter, err.Error())
		}
		rawValues, err := parseFilterComponent(parts[1], "Value")
		if err != nil {
			return nil, invalidFilter(rawFilter, err.Error())
		}
		values, err := ParseFilterValues(rawValues)
		if err != nil {
			return nil, invalidFilter(rawFilter, err.Error())
		}
		if len(values) == 0 {
			return nil, invalidFilter(rawFilter, "filter value is empty")
		}
		return []ResourceFilter{{FieldPath: fieldPath, AcceptableValues: values}}, nil
	case 3:
		serviceName, err := parseFilterComponent(parts[0], "Type")
		if err != nil {
			return nil, invalidFilter(rawFilter, err.Error())
		}
		fieldPath, err := parseFilterComponent(parts[1], "Name")
		if err != nil {
			return nil, invalidFilter(rawFilter, err.Error())
		}
		rawValues, err := parseFilterComponent(parts[2], "Value")
		if err != nil {
			return nil, invalidFilter(rawFilter, err.Error())
		}
		values, err := ParseFilterValues(rawValues)
		if err != nil {
			return nil, invalidFilter(rawFilter, err.Error())
		}
		if len(values) == 0 {
			return nil, invalidFilter(rawFilter, "filter value is empty")
		}
		return []ResourceFilter{{ServiceName: serviceName, FieldPath: fieldPath, AcceptableValues: values}}, nil
	default:
		return nil, invalidFilter(rawFilter, "unexpected semicolon component")
	}
}

func parseFilterComponent(component, name string) (string, error) {
	parts := strings.SplitN(component, "=", 2)
	if len(parts) != 2 || parts[0] != name {
		return "", fmt.Errorf("expected %s= component", name)
	}
	if strings.TrimSpace(parts[1]) == "" {
		return "", fmt.Errorf("%s value is empty", name)
	}
	if name != "Value" && strings.Contains(parts[1], "=") {
		return "", fmt.Errorf("%s value contains an unexpected separator", name)
	}
	return parts[1], nil
}

func invalidFilter(rawFilter, reason string) error {
	return NewFilterParseError(rawFilter, reason)
}

// FilterParseError is the syntax error without any filter text. Callers with
// their own location information can wrap this cause instead of the input.
type FilterParseError struct{ reason string }

func (e *FilterParseError) Error() string { return e.reason }

// NewFilterParseError reports a rejected filter while redacting user-supplied
// values. The reason must describe the syntax without including user input.
func NewFilterParseError(rawFilter, reason string) error {
	return fmt.Errorf("invalid filter %q: %w", filterForError(rawFilter), &FilterParseError{reason})
}

func filterForError(rawFilter string) string {
	originalParts := strings.Split(rawFilter, ";")
	parts := append([]string(nil), originalParts...)
	for i, part := range parts {
		keyValue := strings.SplitN(part, "=", 2)
		if len(keyValue) != 2 {
			parts[i] = "<redacted>"
			continue
		}
		if (keyValue[0] == "Type" || keyValue[0] == "Name") && filterMetadataIsStructural(originalParts, i) {
			continue
		}
		key := keyValue[0]
		if key == "" {
			key = "<empty>"
		}
		parts[i] = key + "=<redacted>"
	}
	return strings.Join(parts, ";")
}

func filterMetadataIsStructural(parts []string, index int) bool {
	switch len(parts) {
	case 1:
		return index == 0 && validFilterComponent(parts[0], "Name")
	case 2:
		return index == 0 &&
			validFilterComponent(parts[0], "Name") &&
			validFilterComponent(parts[1], "Value")
	case 3:
		return (index == 0 || index == 1) &&
			validFilterComponent(parts[0], "Type") &&
			validFilterComponent(parts[1], "Name") &&
			validFilterComponent(parts[2], "Value")
	default:
		return false
	}
}

func validFilterComponent(component, name string) bool {
	_, err := parseFilterComponent(component, name)
	return err == nil
}

func (s *Service) ParseFilters(rawFilters []string) error {
	filters, err := ParseFilters(rawFilters)
	if err != nil {
		return err
	}
	ShortenFilterTypes(filters, s.ProviderName)
	s.Filter = filters
	return nil
}

// ShortenFilterTypes removes the provider prefix from the types in filters. The
// generators, the cleanup and the credential rules compare types without it.
func ShortenFilterTypes(filters []ResourceFilter, provider string) {
	for i := range filters {
		if name := strings.TrimPrefix(filters[i].ServiceName, provider+"_"); name != "" { // "" would select every type
			filters[i].ServiceName = name
		}
	}
}

func (s *Service) GetFilters() []ResourceFilter { return s.Filter }

func (s *Service) ParseFilter(rawFilter string) ([]ResourceFilter, error) {
	filters, err := ParseFilter(rawFilter)
	ShortenFilterTypes(filters, s.ProviderName)
	return filters, err
}

// SelectedIDs returns the IDs that discovery can ask for instead of the whole
// list of a type, or none if it needs the list. Name the types that are found
// only through this one, without the provider prefix: a filter for such a child
// can select one below a parent that is not selected. A filter without a type
// can do so, too. The cleanup still intersects repeated filters.
func (s *Service) SelectedIDs(kind string, children ...string) []string {
	var ids []string
	for _, filter := range s.Filter {
		id := filter.FieldPath == "id" && filter.AcceptableValues != nil
		switch {
		case slices.Contains(children, filter.ServiceName), id && filter.ServiceName == "":
			return nil
		case id && filter.ServiceName == kind:
			ids = append(ids, filter.AcceptableValues...)
		}
	}
	return ids
}

func (s *Service) SetName(name string) {
	s.Name = name
}
func (s *Service) GetName() string {
	return s.Name
}

func (s *Service) InitialCleanup() {
	FilterCleanup(s, true)
}

func (s *Service) PostRefreshCleanup() {
	if len(s.Filter) != 0 {
		FilterCleanup(s, false)
	}
}

func (s *Service) GetArgs() map[string]interface{} {
	return s.Args
}
func (s *Service) SetArgs(args map[string]interface{}) {
	s.Args = args
}

func (s *Service) GetResources() []Resource {
	return s.Resources
}
func (s *Service) SetResources(resources []Resource) {
	s.Resources = resources
}

func (s *Service) InitResources() error {
	panic("implement me")
}

func (s *Service) PostConvertHook() error {
	return nil
}

// PopulateIgnoreKeys applies schema exclusions only to the retained inventory.
func PopulateIgnoreKeys(resources []Resource, wrapper *providerwrapper.ProviderWrapper) error {
	if len(resources) == 0 {
		return nil
	}
	types := make(map[string]struct{})
	for i := range resources {
		types[resources[i].InstanceInfo.Type] = struct{}{}
	}
	keys, err := wrapper.GetReadOnlyAttributes(types)
	if err != nil {
		return err
	}
	for i := range resources {
		r := &resources[i]
		r.IgnoreKeys = append(r.IgnoreKeys, keys[r.InstanceInfo.Type]...)
	}
	return nil
}
