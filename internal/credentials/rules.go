// SPDX-License-Identifier: Apache-2.0

// Package credentials decides what happens to a credential that a provider
// reads into a resource. Imports and saved plans use the same rules, so a plan
// cannot publish what an import would leave out.
package credentials

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

// The hosted schema check compares this table with the pinned providers.
// docs/provider-architecture.md describes the decisions.
//
//go:embed sensitive.json
var decisions []byte

const (
	cleared   = "cleared"
	skipped   = "skipped"
	checked   = "checked"
	notSecret = "not-secret"
)

const defaultReason = "it holds a credential that would be written to configuration and state"

// A Rule has the decisions for one resource type.
type Rule struct {
	cleared   []string
	skipped   []string
	checked   []string
	unmarked  []string
	notSecret map[string]bool
	condition
}

var rules = sync.OnceValue(func() map[string]*Rule {
	var table map[string]map[string]map[string]map[string]string // by group, provider, type and path
	if err := json.Unmarshal(decisions, &table); err != nil {
		panic(fmt.Sprintf("invalid credential decisions: %v", err))
	}
	rules := make(map[string]*Rule)
	get := func(kind string) *Rule {
		if rules[kind] == nil {
			rules[kind] = &Rule{notSecret: make(map[string]bool), condition: conditions[kind]}
		}
		return rules[kind]
	}
	for group, providers := range table {
		for _, types := range providers {
			for kind, paths := range types {
				rule := get(kind)
				for path, decision := range paths {
					switch decision {
					case cleared:
						rule.cleared = append(rule.cleared, path)
					case skipped:
						rule.skipped = append(rule.skipped, path)
					case checked:
						rule.checked = append(rule.checked, path)
					case notSecret:
						rule.notSecret[path] = true
					}
					if group == "unmarked" {
						rule.unmarked = append(rule.unmarked, path)
					}
				}
			}
		}
	}
	for kind := range conditions {
		get(kind)
	}
	for _, rule := range rules {
		for _, paths := range [][]string{rule.cleared, rule.skipped, rule.checked, rule.unmarked} {
			slices.Sort(paths)
		}
		if rule.reason == "" {
			rule.reason = defaultReason
		}
	}
	return rules
})

// For returns the rule for a resource type, or nil if it has none.
func For(kind string) *Rule { return rules()[kind] }

// Kinds lists the resource types that have a rule.
func Kinds() []string { return slices.Sorted(maps.Keys(rules())) }

// Unmarked lists credentials that the provider schema does not mark.
func (r *Rule) Unmarked() []string {
	if r == nil {
		return nil
	}
	return r.unmarked
}

// Credential reports a path that always holds a credential, or a value in one.
// The path can have any key of a map.
func (r *Rule) Credential(path string) bool {
	return slices.ContainsFunc(slices.Concat(r.cleared, r.skipped), func(known string) bool {
		want := strings.Split(strings.ReplaceAll(known, ".*", ""), ".")
		names := strings.Split(path, ".")
		if names[0] != want[0] {
			return false
		}
		for _, name := range names {
			if len(want) != 0 && name == want[0] {
				want = want[1:]
			}
		}
		return len(want) == 0
	})
}

// NotSecret reports a value that the provider marks as sensitive, but that is
// not a credential.
func (r *Rule) NotSecret(path string) bool { return r != nil && r.notSecret[path] }

// Cleared lists what an import removes from configuration and state.
func (r *Rule) Cleared() []string { return r.cleared }

// Skipped lists arguments that must be empty, or the resource is not imported.
func (r *Rule) Skipped() []string { return r.skipped }

// Checked lists arguments that must not have a credential. With exact, only
// the condition of the resource type decides what counts as one.
func (r *Rule) Checked() (paths []string, exact bool) { return r.checked, r.exact }

// Conditional reports a rule that the table alone does not describe.
func (r *Rule) Conditional() bool { return r.unsafe != nil }

// Applies reports whether the rule can change or refuse a resource.
func (r *Rule) Applies() bool {
	return r != nil && (len(r.cleared) != 0 || len(r.skipped) != 0 || len(r.checked) != 0 || r.unsafe != nil)
}

// Reason explains a refusal. It never has a value from the resource.
func (r *Rule) Reason() string { return r.reason }

// OnRequest reports that a resource can still be imported by its exact ID.
func (r *Rule) OnRequest() bool { return r.onRequest }

// SecretID reports that the ID is itself a credential, so no message may have it.
func (r *Rule) SecretID() bool { return r.secretID }

// Unsafe reports a representation of a resource that must not be written.
func (r *Rule) Unsafe(values map[string]any) bool {
	if holds(values, r.skipped...) || r.unsafe != nil && r.unsafe(values) {
		return true
	}
	return !r.exact && slices.ContainsFunc(r.checked, func(path string) bool {
		return anyText(values, path, func(_, text string) bool { return Known(text) })
	})
}

// Uncleared reports a value that an import would have removed.
func (r *Rule) Uncleared(values map[string]any) bool { return holds(values, r.cleared...) }

// Views decodes each representation of a resource: configuration, typed state
// and flat state. A saved plan can have a value in only one of them. Empty
// ones are omitted.
func Views(attributes map[string]string, typed []byte, configurations ...map[string]any) ([]map[string]any, error) {
	views := make([]map[string]any, 0, 2+len(configurations))
	add := func(values map[string]any) {
		if len(values) != 0 {
			views = append(views, values)
		}
	}
	for _, values := range configurations {
		if len(values) == 0 {
			continue
		}
		raw, err := json.Marshal(values)
		if err != nil {
			return nil, err
		}
		if values, err = decode(raw); err != nil {
			return nil, err
		}
		add(values)
	}
	if len(typed) != 0 {
		values, err := decode(typed)
		if err != nil {
			return nil, err
		}
		add(values)
	}
	if len(attributes) != 0 {
		add(expand(attributes))
	}
	return views, nil
}
