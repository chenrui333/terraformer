// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/credentials"
	"github.com/chenrui333/terraformer/terraformutils/typedjson"
)

// RemoveAttribute clears attributes in every representation of a refreshed
// resource, for values which must not reach configuration or state. The paths
// name nested blocks without their indexes. The old plugin SDK computes a
// missing collection again in the next plan, so its state keeps an empty one.
func (r *Resource) RemoveAttribute(paths ...string) error {
	if len(paths) == 0 {
		return nil
	}
	steps := make([][]string, len(paths))
	for i, path := range paths {
		steps[i] = strings.Split(path, ".")
		visitAttribute(r.Item, steps[i], func(block map[string]any, name string) { delete(block, name) })
	}
	if len(r.AdditionalFields) != 0 {
		// The configuration already has these fields, so a whole block can go.
		// Generators share the map between resources.
		r.AdditionalFields = maps.Clone(r.AdditionalFields)
		for _, steps := range steps {
			delete(r.AdditionalFields, steps[0])
		}
	}
	state := r.InstanceState
	for key := range state.Attributes {
		inside := func(steps []string) bool { return credentials.MatchFlat(key, steps) }
		switch {
		case !slices.ContainsFunc(steps, inside):
		case r.emptyIsUnset && !slices.ContainsFunc(steps, func(steps []string) bool { return inside(steps) && !isSizeOf(key, steps) }):
			state.Attributes[key] = "0"
		default:
			delete(state.Attributes, key)
		}
	}
	if len(state.TypedAttributes) == 0 {
		return nil
	}
	attrs, err := typedjson.UnmarshalObject(state.TypedAttributes)
	if err != nil {
		return err
	}
	found := false
	for _, steps := range steps {
		visitAttribute(attrs, steps, func(block map[string]any, name string) { block[name], found = r.removed(block[name]), true })
	}
	if !found {
		return nil
	}
	raw, err := json.Marshal(attrs)
	if err != nil {
		return err
	}
	state.SetTypedAttributes(raw)
	return nil
}

// removed returns what typed state has instead of a value.
func (r *Resource) removed(value any) any {
	if r.emptyIsUnset {
		switch value.(type) {
		case map[string]any:
			return map[string]any{}
		case []any:
			return []any{}
		}
	}
	return nil
}

// isSizeOf tells if a key of flat state has the size of the collection at an
// argument path, and not of one inside it.
func isSizeOf(key string, path []string) bool {
	last := strings.LastIndexByte(key, '.')
	if last < 0 || key[last:] != ".#" && key[last:] != ".%" {
		return false
	}
	collection := key[:last]
	parent := collection[:max(strings.LastIndexByte(collection, '.'), 0)]
	return credentials.MatchFlat(collection, path) && !credentials.MatchFlat(parent, path)
}

// OmitZero leaves arguments that hold zero out of the configuration of each
// resource of a type. Providers read an unset number in a block as zero. The
// state and the schema do not tell it from a real zero, so list only arguments
// for which the provider rejects zero.
func (s *Service) OmitZero(resourceType string, paths ...string) {
	s.OmitValue(resourceType, "0", paths...)
}

// OmitValue leaves out arguments that have a value which the provider uses as
// their default, but refuses in a configuration.
func (s *Service) OmitValue(resourceType, value string, paths ...string) {
	for i := range s.Resources {
		if s.Resources[i].InstanceInfo.Type != resourceType {
			continue
		}
		for _, path := range paths {
			visitAttribute(s.Resources[i].Item, strings.Split(path, "."), func(block map[string]any, name string) {
				if fmt.Sprint(block[name]) == value {
					delete(block, name)
				}
			})
		}
	}
}

// visitAttribute calls visit for each block that has the attribute. The step
// "*" is any map key, or any entry of a list that older providers have instead.
func visitAttribute(value any, steps []string, visit func(block map[string]any, name string)) {
	entry, keyed := steps, steps[0] == "*" && len(steps) > 1
	if keyed {
		entry = steps[1:]
	}
	switch value := value.(type) {
	case map[string]any:
		if keyed {
			for _, item := range value {
				visitAttribute(item, entry, visit)
			}
			return
		}
		child, ok := value[steps[0]]
		if ok && len(steps) == 1 {
			visit(value, steps[0])
		} else if ok {
			visitAttribute(child, steps[1:], visit)
		}
	case []any:
		for _, item := range value {
			visitAttribute(item, entry, visit)
		}
	case []map[string]any:
		for _, item := range value {
			visitAttribute(item, entry, visit)
		}
	}
}
