// SPDX-License-Identifier: Apache-2.0

package adoption

import "github.com/chenrui333/terraformer/internal/inventory"

// Group counts findings, not raw state instances. A finding shared by two
// workspaces contributes once in each; counts across workspaces may overlap.
type Group struct {
	Account   string `json:"account"`
	Region    string `json:"region"`
	Service   string `json:"service"`
	Type      string `json:"type"`
	State     int    `json:"state,omitempty"`
	Workspace string `json:"workspace,omitempty"`
	Ownership string `json:"ownership,omitempty"`
	Readiness string `json:"readiness"`
	Status    string `json:"status"`
	Count     int    `json:"count"`
}

func (f *Finding) readiness() string {
	switch {
	case f.Status == "unsupported":
		return "unsupported"
	case f.Coverage != inventory.Complete:
		return "insufficient_coverage"
	case f.Withheld != "" || f.Ownership != "account":
		return "blocked"
	case f.Block != "":
		return "review_block"
	case f.Status == "managed" && len(f.Owners) == 1 && !f.Owners[0].Tainted:
		return "managed"
	case f.Status == "unmanaged":
		return "review_ownership"
	default:
		return "blocked"
	}
}

func (r *Report) summarize(current scope) {
	r.Region = current.Region
	r.Summary = []Group{}
	indexes := make(map[Group]int)
	add := func(g Group) {
		if n, ok := indexes[g]; ok {
			r.Summary[n].Count++
			return
		}
		indexes[g] = len(r.Summary)
		g.Count = 1
		r.Summary = append(r.Summary, g)
	}
	for i := range r.Findings {
		f := &r.Findings[i]
		if f.Account == "" {
			f.Account = current.Account
		}
		spec, _ := inventory.Lookup(f.Type)
		f.Service = spec.Service
		f.Readiness = f.readiness()
		g := Group{Account: f.Account, Region: current.Region, Service: f.Service, Type: f.Type,
			Ownership: f.Ownership, Readiness: f.Readiness, Status: f.Status}
		if len(f.Owners) == 0 {
			add(g)
			continue
		}
		// States are loaded in order. Owners from one state are contiguous.
		for _, owner := range f.Owners {
			if owner.State != g.State {
				g.State, g.Workspace = owner.State, owner.Workspace
				add(g)
			}
		}
	}
}
