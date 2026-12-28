// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"cmp"
	"slices"

	"github.com/chenrui333/terraformer/internal/sorting"
)

// ExpiryNotice is how many days ahead an active decision is reported to expire.
const ExpiryNotice = 14

// Explanation says in plain words why evidence is missing, too old or about to
// lapse. The text is fixed: it never contains anything from the evidence.
type Explanation struct {
	Code string `json:"code"`
	// Empty if the explanation concerns the whole assessment.
	Sides   []string `json:"sides"`
	Meaning string   `json:"meaning"`
	Action  string   `json:"action"`
}

// explanations is in report order: ownership and discovery, age, decisions.
var explanations = []Explanation{
	{Code: "state_not_supplied",
		Meaning: "No Terraform state was supplied, so nothing is known about who owns these resources. This does not mean that they are unmanaged.",
		Action:  "List the state of every workspace for this side under states in the manifest."},
	{Code: stateLost,
		Meaning: "An earlier review had a state that is not listed now, and no new state took over what it held.",
		Action:  "List the state of that workspace again. If it was retired, list its empty state and use that review as the next previous one."},
	{Code: nameless,
		Meaning: "One of the reviews lists a state without a lineage. Nothing can show whether a later state is the same one, so this series cannot settle who owns what.",
		Action:  "Give the state a lineage, for example by writing it again with a current Terraform. Then start a new history with a review that lists it."},
	{Code: scanLost,
		Meaning: "An earlier review had scans of a type, account and region that no listed inventory covers now. What they showed may still be there.",
		Action:  "List that inventory again, or scan the same types again. A scan that finds nothing is enough."},
	{Code: "no_observations",
		Meaning: "The inventory of this side contains no resources of its own.",
		Action:  "Check the account, region and types of the scan. Rescan if any of them was wrong."},
	{Code: "insufficient_discovery",
		Meaning: "Some resources or settings were not read. A resource that is not listed may still exist.",
		Action:  "Look under Coverage gaps, fix the read permissions, select every needed type and scan this side again."},
	{Code: "missing_dependency",
		Meaning: "A resource depends on another one that no supplied inventory contains.",
		Action:  "Add an inventory that covers it under context. If the other side holds it, use the inventory of that side. Otherwise confirm it by hand."},
	{Code: "inferred_dependency",
		Meaning: "A dependency was guessed from a reference that names no account, region or type.",
		Action:  "Confirm by hand what the resource depends on."},
	{Code: "state_out_of_scope",
		Meaning: "The state also contains resources that this inventory cannot confirm, because of their type, account or region.",
		Action:  "Scan the missing types, or assess the other account or region separately. It is expected if a workspace spans several."},
	{Code: "configuration_not_observed",
		Meaning: "Paired resources of this type have no settings that can be compared. Matching names do not show that settings match.",
		Action:  "Compare their settings by hand."},
	{Code: "unclassified",
		Meaning: "The review is incomplete for a reason that this report cannot name.",
		Action:  "Read the private report."},
	{Code: "mapping_not_supplied",
		Meaning: "Without a mapping, resources in different accounts or regions are not paired. Each one looks missing or unexpected.",
		Action:  "List the reviewed pairs in a file and name it under mapping."},
	{Code: "stale",
		Meaning: "An inventory was completed longer ago than --max-age allows. Resources may have changed since.",
		Action:  "Scan this side again and list the new file. Raise --max-age only if older evidence is acceptable."},
	{Code: "unverified",
		Meaning: "An inventory does not record when it was completed, so its age cannot be checked.",
		Action:  "Scan this side again with --snapshot-version 2."},
	{Code: "contradictory",
		Meaning: "An inventory was completed after the time of this assessment.",
		Action:  "Check the clock of the machine that scanned, and the value of --as-of if you set one."},
	{Code: "age_not_checked",
		Meaning: "The age of the inventories was not checked, so this result may describe an old situation.",
		Action:  "Set --max-age, for example 24h."},
	{Code: "policy_unmatched",
		Meaning: "A recorded decision names a resource that this inventory does not contain.",
		Action:  "Correct its side and key. If the resource is gone, confirm that and remove the decision."},
	{Code: "policy_unverified",
		Meaning: "A recorded decision could not be checked, because its partition differs or its type was not fully scanned.",
		Action:  "Correct the partition, or scan the type again."},
	{Code: "policy_ambiguous",
		Meaning: "Several recorded decisions name the same resource.",
		Action:  "Keep one decision for each resource."},
	{Code: "policy_expired",
		Meaning: "A recorded decision is past its last valid day, so its resource blocks again.",
		Action:  "End the exception, or have the owner renew the decision with a new date."},
	{Code: "policy_expires_soon",
		Meaning: "An active decision expires within 14 days. Its resource will then block.",
		Action:  "Plan to end the exception, or have the owner review the date now."},
}

// explain selects the explanations that apply to this report.
func (r *Report) explain(in Input) {
	sides := make(map[string][]string)
	add := func(code string, side ...string) {
		for _, s := range side {
			if !slices.Contains(sides[code], s) {
				sides[code] = append(sides[code], s)
			}
		}
		if len(side) == 0 {
			sides[code] = []string{}
		}
	}
	for _, g := range r.Evidence.Incomplete {
		add(g.Reason, g.Side)
	}
	for _, f := range freshness(in) {
		if in.MaxAge > 0 || f.Status == "contradictory" {
			add(f.Status, f.Side)
		}
	}
	if in.MaxAge == 0 {
		add("age_not_checked")
	}
	for _, d := range r.Decisions {
		add("policy_"+d.Status, d.Side)
		if d.ExpiresSoon {
			add("policy_expires_soon", d.Side)
		}
	}
	if slices.Contains(r.NotSupplied, "mapping") {
		add("mapping_not_supplied")
	}
	for _, e := range explanations {
		if found, ok := sides[e.Code]; ok {
			// The same order as every other list.
			sorting.Func(found, func(a, b string) int { return cmp.Compare(b, a) })
			e.Sides = found
			r.Explanations = append(r.Explanations, e)
		}
	}
}
