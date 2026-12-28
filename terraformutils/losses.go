// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"maps"
	"slices"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

// LossCheck finds resources that leave a service after refresh without a
// reason. Hooks can drop resources, and a hook that does not say so must not
// make an import look complete.
type LossCheck struct {
	filters  []ResourceFilter
	skips    *importreport.Skips
	rows     []lossRow
	recorded map[string]int
	// objects that an ID filter names
	requested map[*tfcompat.InstanceInfo]bool
}

// Hooks move, copy and rename resources, but keep these pointers. The rest is
// what filters read.
type lossRow struct {
	info     *tfcompat.InstanceInfo
	state    *tfcompat.InstanceState
	item     map[string]any
	provider string
}

// NewLossCheck remembers the resources of a service. Pass its filters only if
// the next step applies them: a later step can have changed what they read.
// Without a collector there is nobody to tell, so it does nothing.
func NewLossCheck(service ServiceGenerator, filters []ResourceFilter, skips *importreport.Skips) *LossCheck {
	resources := service.GetResources()
	if skips == nil || len(resources) == 0 {
		return nil
	}
	check := &LossCheck{filters: filters, skips: skips, rows: make([]lossRow, len(resources)), recorded: skips.Explained()}
	for i := range resources {
		r := &resources[i]
		check.rows[i] = lossRow{r.InstanceInfo, r.InstanceState, r.Item, r.Provider}
	}
	return check
}

// remember tells the check which objects the user asked for by ID.
func (c *LossCheck) remember(check *FilterCheck) *LossCheck {
	if c != nil && check != nil {
		c.requested = check.objects
	}
	return c
}

// Finish counts what neither the remaining resources, nor a filter, nor a
// recorded reason explains. Other services can also hold a resource now.
func (c *LossCheck) Finish(remaining []Resource, others ...[]Resource) {
	if c == nil {
		return
	}
	lost := c.missing(remaining)
	if len(lost) == 0 {
		return
	}
	kept := make(map[resourceIdentity][]*tfcompat.InstanceState)
	states := make(map[*tfcompat.InstanceState]bool)
	infos := make(map[*tfcompat.InstanceInfo]bool)
	for _, resources := range slices.Concat(others, [][]Resource{remaining}) {
		for i := range resources {
			r := &resources[i]
			states[r.InstanceState], infos[r.InstanceInfo] = true, true
			if key, ok := identityOf(r); ok {
				kept[key] = append(kept[key], r.InstanceState)
			}
		}
	}
	unexplained := make(map[string]int)
	for _, row := range lost {
		r := Resource{InstanceInfo: row.info, InstanceState: row.state, Item: row.item, Provider: row.provider}
		key, ok := identityOf(&r)
		// Some IDs are unique only below a parent, which is another attribute.
		duplicate := ok && slices.ContainsFunc(kept[key], func(state *tfcompat.InstanceState) bool {
			return maps.Equal(state.Attributes, row.state.Attributes)
		})
		if states[row.state] || infos[row.info] || duplicate || c.filtered(r) {
			continue
		}
		if c.requested[row.info] {
			c.skips.Lost(row.info.Type)
		}
		unexplained[row.info.Type]++
	}
	// A reason without a type can belong to any of them.
	recorded := c.skips.Explained()
	untyped := recorded[""] - c.recorded[""]
	for _, typ := range slices.Sorted(maps.Keys(unexplained)) {
		n := unexplained[typ] - (recorded[typ] - c.recorded[typ])
		if n > 0 && untyped > 0 {
			used := min(n, untyped)
			n, untyped = n-used, untyped-used
		}
		c.skips.Add(importreport.Skip{Reason: importreport.ReasonUnexplained, Type: typ, Objects: n})
	}
}

// missing returns the rows that are not remaining in the same order. Most
// hooks drop nothing, so this avoids maps for them.
func (c *LossCheck) missing(remaining []Resource) []lossRow {
	var lost []lossRow
	for _, row := range c.rows {
		if len(remaining) != 0 && remaining[0].InstanceState == row.state {
			remaining = remaining[1:]
			continue
		}
		lost = append(lost, row)
	}
	return lost
}

// The user asked for no resource that an attribute filter rejects.
func (c *LossCheck) filtered(r Resource) bool {
	for i := range c.filters {
		if filter := &c.filters[i]; !filter.isInitial() && !filter.Filter(r) {
			return true
		}
	}
	return false
}
