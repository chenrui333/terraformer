// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
)

var errPlan = errors.New("plan cannot be read")

// planChange has the fields of a change that a finding needs. The values stay
// raw and are dropped with it.
type planChange struct {
	Address  string `json:"address"`
	Previous string `json:"previous_address"`
	Module   string `json:"module_address"`
	Mode     string `json:"mode"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Deposed  string `json:"deposed"`
	Change   struct {
		Actions []string         `json:"actions"`
		Before  jsontext.Value   `json:"before"`
		After   jsontext.Value   `json:"after"`
		Unknown jsontext.Value   `json:"after_unknown"`
		Paths   []jsontext.Value `json:"replace_paths"`
	} `json:"change"`
}

// readPlan reports what a plan says. It streams the changes, because a plan
// repeats every value several times.
func (r *review) readPlan(ctx context.Context, path string, news objectIndex) error {
	f, err := os.Open(path)
	if err != nil {
		return InputError{"--plan", err}
	}
	defer f.Close()
	var format, terraform string
	complete, finished := true, true
	d := jsontext.NewDecoder(bufio.NewReaderSize(f, 64<<10))
	mismatched, unknown := 0, 0
	// Findings of a damaged plan would look complete. Keep none of them.
	groups := r.groups
	r.groups = make(map[group]*collected)
	err = members(d, func(name string) error {
		switch name {
		case "format_version":
			return json.UnmarshalDecode(d, &format)
		case "terraform_version":
			return json.UnmarshalDecode(d, &terraform)
		case "errored":
			var errored bool
			err := json.UnmarshalDecode(d, &errored)
			finished = finished && !errored
			return err
		case "complete":
			return json.UnmarshalDecode(d, &complete)
		case "deferred_changes":
			var deferred []jsontext.Value
			err := json.UnmarshalDecode(d, &deferred)
			finished = finished && len(deferred) == 0
			return err
		case "resource_changes":
			if t, err := d.ReadToken(); err != nil || t.Kind() != jsontext.KindBeginArray {
				return errPlan
			}
			for d.PeekKind() != jsontext.KindEndArray {
				if err := ctx.Err(); err != nil {
					return err
				}
				var c planChange
				if err := json.UnmarshalDecode(d, &c); err != nil {
					return err
				}
				if c.Address == "" || c.Type == "" || c.Mode != "managed" && c.Mode != "data" || len(c.Change.Actions) == 0 {
					return errPlan
				}
				if c.Mode == "data" {
					continue
				}
				if !r.planned(&c, &news) {
					unknown++
				}
				if r.mismatch(&c) {
					mismatched++
				}
			}
			_, err := d.ReadToken()
			return err
		}
		return d.SkipValue()
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		if _, tail := d.ReadToken(); !errors.Is(tail, io.EOF) {
			err = errPlan
		}
	}
	found := r.groups
	r.groups = groups
	gaps := r.new.gaps
	if err != nil || !strings.HasPrefix(format, "1.") || terraform == "" {
		gaps["unreadable-plan"]++
		return nil
	}
	for g, c := range found {
		groups[g] = c
	}
	r.version("plan", "terraform", terraform)
	if !finished || !complete {
		gaps["incomplete-plan"]++
	}
	r.new.count("unknown-plan-action", unknown)
	r.new.count("plan-mismatch", mismatched)
	return nil
}

// mismatch reports a planned resource that the supplied configuration lacks.
func (r *review) mismatch(c *planChange) bool {
	if r.new.files == 0 || slices.Contains(c.Change.Actions, "forget") || slices.Equal(c.Change.Actions, []string{"delete"}) {
		return false
	}
	_, ok := r.new.anywhere[c.Type+"."+c.Name]
	return !ok || c.Module != ""
}

func (r *review) planned(c *planChange, news *objectIndex) bool {
	g := group{planned: true, typ: c.Type}
	before := c.Previous
	if before == "" {
		before = c.Address
	}
	rule, dependents := "", 0
	if raw := c.Change.Before; len(raw) != 0 && raw.Kind() == jsontext.KindBeginObject {
		var values struct{ ID, ARN, Region jsontext.Value }
		if json.Unmarshal(raw, &values, json.MatchCaseInsensitiveNames(true)) == nil {
			text := func(raw jsontext.Value) (s string) {
				if raw.Kind() == jsontext.KindString {
					_ = json.Unmarshal(raw, &s)
				}
				return s
			}
			id := identify(c.Type, text(values.ID), text(values.ARN), text(values.Region))
			if slices.ContainsFunc(news.all(id.key), func(j int32) bool { return id.compatible(&r.new.objects[j].identity) }) {
				rule = "still-imported"
			}
		}
	}
	found := func(g group, after string) { r.find(g, before, after, "", dependents) }
	if c.Previous != "" && c.Previous != c.Address {
		move := g
		move.code, move.effect = "planned-move", None
		found(move, c.Address)
	}
	actions := slices.Clone(c.Change.Actions)
	slices.Sort(actions)
	switch strings.Join(actions, " ") {
	case "no-op", "read":
	case "delete":
		g.code, g.effect, g.rule = "planned-destroy", Destroy, rule
		if c.Deposed != "" {
			g.rule = "deposed"
		}
		found(g, "")
	case "create delete":
		g.code, g.effect = "planned-replace", Replace
		names := firstNames(c.Change.Paths)
		if len(names) == 0 {
			found(g, c.Address)
		}
		for _, name := range names {
			g.argument = publicArgument(name)
			found(g, c.Address)
		}
	case "create":
		g.code, g.effect = "planned-create", Create
		found(g, c.Address)
	case "forget", "create forget":
		g.code, g.effect = "planned-forget", None
		found(g, "")
		if len(actions) == 2 {
			g.code, g.effect = "planned-create", Create
			found(g, c.Address)
		}
	case "update":
		g.code, g.effect = "planned-update", Update
		found(g, c.Address)
		cleared, reduced, ok := lost(c.Change.Before, c.Change.After, c.Change.Unknown)
		for _, name := range cleared {
			g.code, g.argument = "planned-argument", publicArgument(name)
			found(g, c.Address)
		}
		for _, name := range reduced {
			g.code, g.argument = "planned-entries", publicArgument(name)
			found(g, c.Address)
		}
		return ok
	default:
		return false
	}
	return true
}

func firstNames(paths []jsontext.Value) []string {
	var names []string
	for _, raw := range paths {
		var steps []jsontext.Value
		var name string
		if json.Unmarshal(raw, &steps) == nil && len(steps) != 0 && json.Unmarshal(steps[0], &name) == nil && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// lost compares the top level of a change: arguments that end up empty, and
// maps that lose entries.
func lost(before, after, unknown jsontext.Value) (cleared, reduced []string, ok bool) {
	decode := func(raw jsontext.Value) (values map[string]jsontext.Value, ok bool) {
		return values, json.Unmarshal(raw, &values) == nil && values != nil
	}
	b, okBefore := decode(before)
	a, okAfter := decode(after)
	u := map[string]jsontext.Value{}
	if len(unknown) != 0 && unknown.Kind() == jsontext.KindBeginObject {
		u, _ = decode(unknown)
	}
	if !okBefore || !okAfter {
		return nil, nil, false
	}
	for name, was := range b {
		now, pending := a[name], u[name]
		if empty(was) || len(pending) != 0 && pending.Kind() == jsontext.KindTrue {
			continue
		}
		if empty(now) {
			cleared = append(cleared, name)
			continue
		}
		old, isMap := decode(was)
		if next, stillMap := decode(now); isMap && stillMap {
			open, _ := decode(pending)
			for key := range old {
				if _, kept := next[key]; !kept && open[key] == nil {
					reduced = append(reduced, name)
					break
				}
			}
		}
	}
	slices.Sort(cleared)
	slices.Sort(reduced)
	return cleared, reduced, true
}

func empty(raw jsontext.Value) bool {
	switch strings.Join(strings.Fields(string(raw)), "") {
	case "", "null", `""`, "[]", "{}":
		return true
	}
	return false
}
