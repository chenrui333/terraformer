// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"fmt"
	"reflect"
	"strings"
)

func WalkAndGet(path string, data interface{}) []interface{} {
	_, values := walkAndGet(path, data)
	return values
}
func WalkAndCheckField(path string, data interface{}) bool {
	hasField, _ := walkAndGet(path, data)
	return hasField
}

func WalkAndOverride(path, oldValue, newValue string, data interface{}) {
	walkAndOverride(strings.Split(path, "."), map[string]string{oldValue: newValue}, data)
}

func walkAndGet(path string, data interface{}) (bool, []interface{}) {
	val := reflect.ValueOf(data)

	if data == nil {
		if path == "" {
			return true, []interface{}{}
		}
		return false, []interface{}{}
	}

	if isArray(val.Interface()) {
		var arrayValues []interface{}
		for i := 0; i < val.Len(); i++ {
			foundField, fieldValue := walkAndGet(path, val.Index(i).Interface())
			if foundField {
				arrayValues = append(arrayValues, fieldValue...)
			}
		}
		return len(arrayValues) > 0, arrayValues
	}

	if val.Kind() == reflect.Map {
		for _, e := range val.MapKeys() {
			v := val.MapIndex(e)
			pathFirstElement := strings.SplitN(path, ".", 2)
			if e.String() == pathFirstElement[0] {
				var pathReminder = ""
				if len(pathFirstElement) > 1 {
					pathReminder = pathFirstElement[1]
				}
				hasField, value := walkAndGet(pathReminder, v.Interface())
				if !hasField {
					hasField, value = walkAndGet(path, v.Interface())
				}
				return hasField, value
			} else if e.String() == path {
				return walkAndGet("", v.Interface())
			}
		}
	}

	if val.Kind() == reflect.String && path == "" {
		return true, []interface{}{val.Interface()}
	}

	return false, []interface{}{}
}

func walkAndOverride(path []string, links map[string]string, data interface{}) {
	switch fields := data.(type) {
	case []interface{}:
		for _, block := range fields {
			walkAndOverride(path, links, block)
		}
	case map[string]interface{}:
		if value, exists := fields[path[0]]; exists {
			if link, ok := overrideField(path, links, value); ok {
				fields[path[0]] = link
			}
		}
	default:
		// Locally constructed blocks can use typed maps rather than the
		// generic map produced by state conversion or plan decoding.
		m := reflect.ValueOf(data)
		if m.Kind() != reflect.Map || m.Type().Key().Kind() != reflect.String {
			return
		}
		key := reflect.ValueOf(path[0]).Convert(m.Type().Key())
		if field := m.MapIndex(key); field.IsValid() {
			if link, ok := overrideField(path, links, field.Interface()); ok {
				elem := m.Type().Elem()
				replacement := reflect.ValueOf(link)
				if elem.Kind() == reflect.String {
					replacement = replacement.Convert(elem)
				}
				if replacement.Type().AssignableTo(elem) {
					m.SetMapIndex(key, replacement)
				}
			}
		}
	}
}

// overrideField mutates blocks and lists in place. Only scalar matches need
// to be written back into the enclosing map.
func overrideField(path []string, links map[string]string, value interface{}) (string, bool) {
	if len(path) > 1 {
		walkAndOverride(path[1:], links, value)
		return "", false
	}

	switch v := value.(type) {
	case nil:
		return "", false
	case []interface{}:
		for i, elem := range v {
			s, ok := elem.(string)
			if !ok {
				fmt.Printf("Warning: expected string at path: %s, but found: %T\n", path[0], elem)
				continue
			}
			if link, found := links[s]; found {
				v[i] = link
			}
		}
	case []string:
		for i, s := range v {
			if link, found := links[s]; found {
				v[i] = link
			}
		}
	default:
		// Scalar fields historically match their printed representation.
		s, ok := value.(string)
		if !ok {
			s = fmt.Sprint(value)
		}
		link, found := links[s]
		return link, found
	}
	return "", false
}

func isArray(val interface{}) bool { // Go reflect lib can't sometimes detect given value is array
	switch val.(type) {
	case []interface{}:
		return true
	default:
		return false
	}
}
