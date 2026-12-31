// SPDX-License-Identifier: Apache-2.0

package credentials

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

// decode returns generic maps and lists, whatever types the caller used.
func decode(raw []byte) (map[string]any, error) {
	var values map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	err := dec.Decode(&values)
	return values, err
}

var templateMarker = lazyregexp.New(`([$%])[$%]*\{`)

// unescape undoes what hooks do to configuration, so that a value gets the same
// decision before and after them, and in state. Repeated markers count as one,
// because the value can have escaped markers of its own.
func unescape(value any) (string, bool) {
	switch value := value.(type) {
	case map[string]any:
		for key, field := range value {
			if text, ok := unescape(field); ok {
				value[key] = text
			}
		}
	case []any:
		for i, field := range value {
			if text, ok := unescape(field); ok {
				value[i] = text
			}
		}
	case string:
		if !strings.Contains(value, "${") && !strings.Contains(value, "%{") {
			return "", false
		}
		text := templateMarker.ReplaceAllString(value, "${1}{")
		if rest, ok := strings.CutPrefix(text, "%{if true}<<%{endif}"); ok {
			text = "<<" + rest
		}
		return text, true
	}
	return "", false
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

//go:noinline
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

// plainHeaders cannot carry a credential: negotiation, connection and cache
// headers, and those that proxies and tracing add. X-B3 and X-Datadog headers
// are trace IDs too.
var (
	plainHeaders = map[string]bool{
		"accept": true, "accept-charset": true, "accept-encoding": true, "accept-language": true, "cache-control": true, "connection": true,
		"content-encoding": true, "content-language": true, "content-length": true, "content-type": true, "date": true, "dnt": true, "expect": true,
		"host": true, "if-match": true, "if-modified-since": true, "if-none-match": true, "if-range": true, "if-unmodified-since": true,
		"keep-alive": true, "max-forwards": true, "origin": true, "pragma": true, "range": true, "referer": true, "te": true, "trailer": true,
		"transfer-encoding": true, "upgrade": true, "upgrade-insecure-requests": true, "user-agent": true, "x-requested-with": true,

		"forwarded": true, "via": true, "x-forwarded-for": true, "x-forwarded-host": true, "x-forwarded-port": true, "x-forwarded-prefix": true,
		"x-forwarded-proto": true, "x-forwarded-scheme": true, "x-forwarded-server": true, "x-forwarded-ssl": true, "x-real-ip": true,

		"b3": true, "traceparent": true, "tracestate": true, "uber-trace-id": true, "x-amzn-trace-id": true, "x-cloud-trace-context": true,
		"x-correlation-id": true, "x-request-id": true,
	}
	plainPrefixes = []string{"x-b3-", "x-datadog-"}
)

func plainHeader(name, value string) bool {
	name = strings.ToLower(name)
	if name == "referer" && queryCredential(value) || Known(value) {
		return false
	}
	return plainHeaders[name] || slices.ContainsFunc(plainPrefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
}

// PrivateHeaders returns the values of request headers at the argument paths
// that can carry a credential, which is any header outside a list of plain
// ones. The argument is a map of names, a list of maps with a header or key and
// a value, or text such as "Accept=a,Accept-Language=b".
func PrivateHeaders(values map[string]any, paths ...string) []string {
	var private []string
	add := func(name string, value any) {
		text, ok := value.(string)
		if filled(value) && !plainHeader(name, text) {
			if !ok {
				text = "?" // a list, or a dotted name in flat state
			}
			private = append(private, text)
		}
	}
	named := func(fields map[string]any) {
		for name, value := range fields {
			add(name, value)
		}
	}
	for _, path := range paths {
		parent, last := "", path
		if i := strings.LastIndexByte(path, '.'); i >= 0 {
			parent, last = path[:i], path[i+1:]
		}
		each(values, parent, func(value any) bool {
			block, _ := value.(map[string]any)
			switch headers := block[last].(type) {
			case string:
				for header := range strings.SplitSeq(headers, ",") {
					name, value, _ := strings.Cut(header, "=")
					// "Accept=text/html,text/plain;q=0.5" is one header.
					if name = strings.TrimSpace(name); !strings.ContainsAny(name, "/;") {
						add(name, value)
					}
				}
			case map[string]any:
				named(headers)
			case []any:
				for _, item := range headers {
					fields, _ := item.(map[string]any)
					if name, value, ok := listedHeader(fields); ok {
						add(name, value)
					} else {
						named(fields)
					}
				}
			}
			return false
		})
	}
	return private
}

// listedHeader reads an entry of a list or set of headers.
func listedHeader(fields map[string]any) (name string, value any, ok bool) {
	for _, field := range []string{"header", "key"} {
		if header, found := fields[field]; found && (len(fields) == 1 || len(fields) == 2 && fields["value"] != nil) {
			name, _ = header.(string)
			return name, fields["value"], true
		}
	}
	return "", nil, false
}
