// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/typedjson"
)

// RemoveAttribute clears an attribute in every representation of a refreshed
// resource, for values which must not reach configuration or state. The path
// names nested blocks without their indexes.
func (r *Resource) RemoveAttribute(path string) error {
	steps := strings.Split(path, ".")
	visitAttribute(r.Item, steps, func(block map[string]any, name string) { delete(block, name) })
	state := r.InstanceState
	for key := range state.Attributes {
		if flatAttribute(key, steps) {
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
	visitAttribute(attrs, steps, func(block map[string]any, name string) { block[name], found = nil, true })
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

// visitAttribute calls visit for each block that has the attribute.
func visitAttribute(value any, steps []string, visit func(block map[string]any, name string)) {
	switch value := value.(type) {
	case map[string]any:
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
	}
}

// flatAttribute reports whether a flatmap key is the attribute or part of it.
func flatAttribute(key string, steps []string) bool {
	for _, step := range steps {
		name, rest, _ := strings.Cut(key, ".")
		if _, err := strconv.ParseUint(name, 10, 64); err == nil {
			name, rest, _ = strings.Cut(rest, ".")
		}
		if name != step {
			return false
		}
		key = rest
	}
	return true
}
