// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
	"github.com/chenrui333/terraformer/internal/sorting"
)

type declaration struct {
	Side           string `json:"side"`
	Partition      string `json:"partition"`
	Key            string `json:"key"`
	Classification string `json:"classification"`
	Owner          string `json:"owner"`
	Reason         string `json:"reason"`
	Expires        string `json:"expires,omitempty"`
	Reference      string `json:"reference,omitempty"`
}

// Decision omits free text, labels and identifiers. Only private reviews carry
// a digest for tracking changes to the reviewed declaration across reports.
type Decision struct {
	Side           string `json:"side"`
	Node           int    `json:"node,omitempty"`
	Classification string `json:"classification"`
	Status         string `json:"status"`
	Fingerprint    string `json:"fingerprint,omitempty"`
	// Last valid UTC date, if any. In memory only: reports never carry it.
	Expires string `json:"-"`
}

func validClass(s string) bool {
	switch s {
	case "retained", "shared_network", "shared_database", "external_controller", "excluded", "deferred", "dual_running", "manual":
		return true
	}
	return false
}

// ApplyPolicy annotates an existing bilateral review. Declarations never
// remove observations, rewrite ownership or lower the original exit status.
func (r *Report) ApplyPolicy(input io.Reader, now time.Time, source, destination inventory.Snapshot, left, right relationships.Report, show bool) error {
	var policy struct {
		Version      int           `json:"version"`
		Declarations []declaration `json:"declarations"`
	}
	if r.Destination == nil || inventory.Decode(input, &policy) != nil || policy.Version != 1 || len(policy.Declarations) == 0 {
		return errors.New("expected version 1 policy with declarations")
	}
	type target struct{ side, key string }
	type match struct {
		number    int
		partition string
		complete  bool
	}
	selected := make(map[target]match, len(policy.Declarations))
	counts := make(map[target]int, len(policy.Declarations))
	for i, d := range policy.Declarations {
		if (d.Side != "source" && d.Side != "destination") || !validClass(d.Classification) || strings.TrimSpace(d.Owner) == "" || strings.TrimSpace(d.Reason) == "" || d.Partition == "" || !strings.HasPrefix(d.Key, "aws/") || strings.Count(d.Key, "/") != 4 {
			return fmt.Errorf("invalid policy declaration %d: require side, partition, AWS graph key, classification, owner and reason", i+1)
		}
		if d.Expires != "" {
			if _, err := time.Parse(time.DateOnly, d.Expires); err != nil {
				return fmt.Errorf("invalid policy expiry at declaration %d; use YYYY-MM-DD", i+1)
			}
		}
		counts[target{d.Side, d.Key}]++
	}
	index := func(side string, s inventory.Snapshot, g relationships.Report, report *Report) {
		partition := inventory.AWSPartition(s.Region)
		if s.Provenance != nil {
			partition = s.Provenance.Partition
		}
		complete := make(map[string]bool, len(s.Collections))
		for _, c := range s.Collections {
			complete[c.Type] = c.Status == inventory.Complete
		}
		for i, n := range report.Nodes {
			if n.Item == 0 {
				continue
			}
			t := target{side, g.Nodes[i].Key}
			if counts[t] > 0 {
				selected[t] = match{n.Number, partition, complete[n.Type]}
			}
		}
	}
	index("source", source, left, r)
	index("destination", destination, right, r.Destination)
	today := now.UTC().Format(time.DateOnly)
	for _, d := range policy.Declarations {
		t := target{d.Side, d.Key}
		m := selected[t]
		status := "active"
		switch {
		case m.number == 0:
			status = "unmatched"
		case m.partition == "" || m.partition != d.Partition || !m.complete:
			status = "unverified"
		case d.Expires != "" && d.Expires < today:
			status = "expired"
		}
		result := r
		if d.Side == "destination" {
			result = r.Destination
		}
		code := 6
		if status == "unverified" || status == "unmatched" {
			code = 3
		}
		if counts[t] > 1 {
			result.flag("policy_ambiguous", 6)
			r.flag("policy_ambiguous", 6)
			if status == "active" {
				status = "ambiguous"
			}
		}
		decision := Decision{Side: d.Side, Node: m.number, Classification: d.Classification, Status: status, Expires: d.Expires}
		if show {
			data, err := json.Marshal(d)
			if err != nil {
				return err
			}
			decision.Fingerprint = fmt.Sprintf("%x", sha256.Sum256(data))
		}
		r.Decisions = append(r.Decisions, decision)
		reason := "policy_" + status
		if m.number != 0 {
			result.Nodes[m.number-1].mark(reason)
		}
		result.flag(reason, code)
		r.flag(reason, code)
	}
	sorting.Func(r.Decisions, func(a, b Decision) int {
		return cmp.Or(cmp.Compare(a.Side, b.Side), cmp.Compare(a.Node, b.Node), cmp.Compare(a.Classification, b.Classification), cmp.Compare(a.Status, b.Status), cmp.Compare(a.Fingerprint, b.Fingerprint))
	})
	for _, side := range []*Report{r, r.Destination} {
		for i := range side.Nodes {
			n := &side.Nodes[i]
			n.Reasons = slices.DeleteFunc(n.Reasons, func(reason string) bool { return reason == "ready_for_review" })
			slices.Sort(n.Reasons)
		}
		slices.Sort(side.Reasons)
	}
	return nil
}
