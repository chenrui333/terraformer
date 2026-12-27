// SPDX-License-Identifier: Apache-2.0

package credentials

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// decode returns generic maps and lists, whatever types the caller used.
func decode(raw []byte) (map[string]any, error) {
	var values map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	err := dec.Decode(&values)
	return values, err
}

// expand rebuilds the structure of flat state. It has no schema, so a dot in a
// map key adds a level. The checks below look at every level.
func expand(attributes map[string]string) map[string]any {
	root := make(map[string]any)
	for path, value := range attributes {
		steps := strings.Split(path, ".")
		last := len(steps) - 1
		if steps[last] == "#" || steps[last] == "%" {
			continue // the size of a list or map
		}
		node := root
		for _, step := range steps[:last] {
			child, ok := node[step].(map[string]any)
			if !ok {
				child = make(map[string]any)
				if scalar, ok := node[step]; ok {
					child[""] = scalar
				}
				node[step] = child
			}
			node = child
		}
		if child, ok := node[steps[last]].(map[string]any); ok {
			child[""] = value
		} else {
			node[steps[last]] = value
		}
	}
	return lists(root, "", attributes).(map[string]any)
}

// lists replaces the maps that stand for lists and sets.
func lists(value any, path string, attributes map[string]string) any {
	node, ok := value.(map[string]any)
	if !ok {
		return value
	}
	list := path != "" && attributes[path+".%"] == ""
	for key, child := range node {
		if _, err := strconv.ParseUint(key, 10, 64); err != nil {
			list = false
		}
		node[key] = lists(child, strings.TrimPrefix(path+"."+key, "."), attributes)
	}
	if !list {
		return node
	}
	items := make([]any, 0, len(node))
	for _, child := range node {
		items = append(items, child)
	}
	return items
}

// each calls visit for the values at an argument path until it returns true.
// The path names nested blocks without their indexes. The step "*" is any map
// key, which flat state splits at its dots, or any entry of a list that older
// provider versions have instead of the map.
func each(value any, path string, visit func(any) bool) bool {
	step, rest, _ := strings.Cut(path, ".")
	switch value := value.(type) {
	case nil:
		return false
	case []any:
		return slices.ContainsFunc(value, func(item any) bool {
			return each(item, path, visit) || step == "*" && each(item, rest, visit)
		})
	case map[string]any:
		if path == "" {
			return visit(value)
		}
		if step != "*" {
			return each(value[step], rest, visit)
		}
		for _, item := range value {
			if each(item, rest, visit) {
				return true
			}
			if _, ok := item.(map[string]any); ok && each(item, path, visit) {
				return true
			}
		}
		return false
	default:
		return path == "" && visit(value)
	}
}

// MatchFlat reports whether a key of flat state is at or below an argument
// path. The path is the same as for each.
func MatchFlat(key string, path []string) bool {
	if len(path) == 0 {
		return true
	}
	if key == "" {
		return false
	}
	step, rest, _ := strings.Cut(key, ".")
	if path[0] == "*" {
		return MatchFlat(rest, path[1:]) || MatchFlat(rest, path)
	}
	if step == path[0] {
		return MatchFlat(rest, path[1:])
	}
	_, err := strconv.ParseUint(step, 10, 64) // an index
	return err == nil && MatchFlat(rest, path)
}

// filled reports a value that is not null, empty or a structure of those.
func filled(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return value != ""
	case []any:
		return slices.ContainsFunc(value, filled)
	case map[string]any:
		for _, item := range value {
			if filled(item) {
				return true
			}
		}
		return false
	default:
		return true
	}
}

func holds(values any, paths ...string) bool {
	return slices.ContainsFunc(paths, func(path string) bool { return each(values, path, filled) })
}

// anyText reports whether a string at or below the path matches. The name is
// the closest map key, which is an argument or a key that the user chose.
func anyText(values any, path string, match func(name, text string) bool) bool {
	var walk func(name string, value any) bool
	walk = func(name string, value any) bool {
		switch value := value.(type) {
		case string:
			return value != "" && match(name, value)
		case []any:
			return slices.ContainsFunc(value, func(item any) bool { return walk(name, item) })
		case map[string]any:
			for key, item := range value {
				if walk(key, item) {
					return true
				}
			}
		}
		return false
	}
	return each(values, path, func(value any) bool { return walk(path[strings.LastIndexByte(path, '.')+1:], value) })
}

func text(values any, path string) string {
	var found string
	each(values, path, func(value any) bool {
		found, _ = value.(string)
		return found != ""
	})
	return found
}

// plainHeaders never carry a credential. Many checks send Cache-Control.
var plainHeaders = []string{"accept", "accept-encoding", "accept-language", "cache-control", "content-type", "host", "pragma", "user-agent"}

// PrivateHeaders returns the values of request headers at the argument paths
// that can carry a credential, which is any header outside a short list. The
// argument is a map of names, a list of maps with a header or key and a value, or
// text such as "Accept=a,Accept-Language=b".
func PrivateHeaders(values map[string]any, paths ...string) []string {
	var private []string
	add := func(name string, value any) {
		if !slices.Contains(plainHeaders, strings.ToLower(name)) && filled(value) {
			header, ok := value.(string)
			if !ok {
				header = "?" // a dotted name in flat state
			}
			private = append(private, header)
		}
	}
	for _, path := range paths {
		each(values, path, func(value any) bool {
			fields, ok := value.(map[string]any)
			if !ok {
				list, _ := value.(string)
				for header := range strings.SplitSeq(list, ",") {
					name, value, _ := strings.Cut(header, "=")
					// "Accept=text/html,text/plain;q=0.5" is one header.
					if name = strings.TrimSpace(name); !strings.ContainsAny(name, "/;") {
						add(name, value)
					}
				}
				return false
			}
			for _, field := range []string{"header", "key"} {
				if header, ok := fields[field]; ok && (len(fields) == 1 || len(fields) == 2 && fields["value"] != nil) {
					name, _ := header.(string)
					add(name, fields["value"])
					return false
				}
			}
			for name, value := range fields {
				add(name, value)
			}
			return false
		})
	}
	return private
}
