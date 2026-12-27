// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/typedjson"
)

// RemoveAttribute clears attributes in every representation of a refreshed
// resource, for values which must not reach configuration or state. The paths
// name nested blocks without their indexes.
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
		if slices.ContainsFunc(steps, func(steps []string) bool { return flatAttribute(key, steps) }) {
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
		visitAttribute(attrs, steps, func(block map[string]any, name string) { block[name], found = nil, true })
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

// OmitZero leaves arguments that hold zero out of the configuration of each
// resource of a type. Providers read an unset number in a block as zero. The
// state and the schema do not tell it from a real zero, so list only arguments
// for which the provider rejects zero.
func (s *Service) OmitZero(resourceType string, paths ...string) {
	for i := range s.Resources {
		if s.Resources[i].InstanceInfo.Type != resourceType {
			continue
		}
		for _, path := range paths {
			visitAttribute(s.Resources[i].Item, strings.Split(path, "."), func(block map[string]any, name string) {
				if fmt.Sprint(block[name]) == "0" {
					delete(block, name)
				}
			})
		}
	}
}

// visitAttribute calls visit for each block that has the attribute. The step
// "*" is any map key.
func visitAttribute(value any, steps []string, visit func(block map[string]any, name string)) {
	switch value := value.(type) {
	case map[string]any:
		if steps[0] == "*" && len(steps) > 1 {
			for _, item := range value {
				visitAttribute(item, steps[1:], visit)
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
			visitAttribute(item, steps, visit)
		}
	case []map[string]any:
		for _, item := range value {
			visitAttribute(item, steps, visit)
		}
	}
}

// flatAttribute reports whether a flatmap key is the attribute or part of it.
// The step "*" is any map key.
func flatAttribute(key string, steps []string) bool {
	for _, step := range steps {
		name, rest, _ := strings.Cut(key, ".")
		if _, err := strconv.ParseUint(name, 10, 64); err == nil {
			name, rest, _ = strings.Cut(rest, ".")
		}
		if name != step && step != "*" {
			return false
		}
		key = rest
	}
	return true
}
