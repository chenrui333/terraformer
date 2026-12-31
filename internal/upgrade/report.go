// SPDX-License-Identifier: Apache-2.0

// Package upgrade compares the output of an older Terraformer with a new one.
// It reads local files only. Reports carry codes, resource types, argument
// names and counts, never addresses, IDs, values or paths. A plan and static
// files are different evidence, so their findings never mix.
package upgrade

import (
	"bufio"
	"cmp"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"slices"
	"strconv"

	"github.com/chenrui333/terraformer/internal/document"
	"github.com/chenrui333/terraformer/internal/sorting"
)

// Values of Report.Result.
const (
	Findings   = "findings"
	Incomplete = "incomplete"  // evidence is missing, with or without findings
	NoFindings = "no_findings" // not a promise that nothing changes
)

// docs/schemas/upgrade-review-v1.schema.json describes the encoding.
type Report struct {
	Version  int       `json:"version"`
	Result   string    `json:"result"`
	Notice   string    `json:"notice"`
	Versions []Version `json:"versions"`
	Old      Counts    `json:"old"`
	New      Counts    `json:"new"`
	// Planned is nil without a readable plan.
	Planned  *Section `json:"planned"`
	Inferred Section  `json:"inferred"`
	// Unsupported lists what files alone do not allow to compare.
	Unsupported []Comparison `json:"unsupported"`
	// Coverage counts the old resources that a plan covers.
	Coverage Coverage `json:"plan_coverage"`
	// Declared counts changes that moved and removed blocks already describe.
	Declared int `json:"declared"`
	// Unequal counts matched resources with other attributes in state.
	Unequal  int     `json:"changed_state"`
	Evidence []Gap   `json:"incomplete_evidence"`
	Limits   []Limit `json:"limits"`

	private Private
}

type Version struct {
	Side    string `json:"side"`
	Tool    string `json:"tool"`
	Version string `json:"version"`
}

type Counts struct {
	Resources      int `json:"resources"`
	States         int `json:"states"`
	Configurations int `json:"configuration_files"`
	Manifests      int `json:"manifests"`
}

type Section struct {
	Findings []Finding `json:"findings"`
}

type Coverage struct {
	Resources int `json:"resources"`
	Planned   int `json:"planned"`
}

// A Comparison was not possible for one or more resources.
type Comparison struct {
	Number      int    `json:"number"`
	Code        string `json:"code"`
	Type        string `json:"type,omitempty"`
	Argument    string `json:"argument,omitempty"`
	Path        string `json:"path,omitempty"`
	Resources   int    `json:"resources"`
	WithoutPlan int    `json:"without_plan"`
	Meaning     string `json:"meaning"`
	Action      string `json:"action"`
}

// A Finding describes one or more resources with the same problem.
type Finding struct {
	Number   int    `json:"number"`
	Code     string `json:"code"`
	Side     string `json:"side,omitempty"`
	Effect   string `json:"effect"`
	Type     string `json:"type,omitempty"`
	NewType  string `json:"new_type,omitempty"`
	Argument string `json:"argument,omitempty"`
	// Path is the whole path of an argument inside of a block.
	Path string `json:"path,omitempty"`
	Rule string `json:"rule,omitempty"`
	// Possible is a reason that the outcome gives for the type, not the object.
	Possible   string `json:"possible_reason,omitempty"`
	Detail     string `json:"detail,omitempty"`
	Resources  int    `json:"resources"`
	References int    `json:"references"`
	// WithoutPlan counts the resources of an inferred finding that no plan covers.
	WithoutPlan int    `json:"without_plan,omitempty"`
	Meaning     string `json:"meaning"`
	Action      string `json:"action"`
}

type Gap struct {
	Side  string `json:"side"`
	Code  string `json:"code"`
	Count int    `json:"count"`
	// Types is empty if the gap is not about resources.
	Types   []TypeCount `json:"types,omitempty"`
	Meaning string      `json:"meaning"`
	Action  string      `json:"action"`
}

type TypeCount struct {
	Type      string `json:"type,omitempty"`
	Resources int    `json:"resources"`
}

type Limit struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

// Private has the addresses behind each finding number. Never publish it.
type Private struct {
	Version  int              `json:"version"`
	Findings []PrivateFinding `json:"findings"`
	Gaps     []PrivateGap     `json:"gaps,omitempty"`
}

type PrivateGap struct {
	Side      string      `json:"side"`
	Code      string      `json:"code"`
	Resources []Reference `json:"resources"`
}

type PrivateFinding struct {
	Number    int         `json:"number"`
	Code      string      `json:"code"`
	Resources []Reference `json:"resources"`
}

type Reference struct {
	Folder string `json:"folder,omitempty"`
	Old    string `json:"old,omitempty"`
	New    string `json:"new,omitempty"`
}

const notice = "Offline evidence for a human reviewer. No finding does not mean that nothing changes. This report never approves an apply."

func (r *review) report() *Report {
	out := &Report{Version: 1, Notice: notice, Versions: []Version{}, Inferred: Section{[]Finding{}}, Unsupported: []Comparison{}, Declared: r.accepted, Unequal: r.unequal,
		Evidence: []Gap{}, Limits: slices.Clone(limits), private: Private{Version: 1, Findings: []PrivateFinding{}}}
	if len(r.plans) != 0 {
		out.Planned = &Section{[]Finding{}}
	} else {
		out.Limits = append(out.Limits, Limit{"no-plan", "Without a plan, every effect is a guess from files."})
	}
	groups := make([]group, 0, len(r.groups))
	for g := range r.groups {
		groups = append(groups, g)
	}
	order := []class{fromPlan, fromFiles, notCompared, notSupplied}
	sorting.Func(groups, func(a, b group) int {
		return cmp.Or(slices.Index(order, a.class)-slices.Index(order, b.class), slices.Index(effectOrder, a.effect)-slices.Index(effectOrder, b.effect), cmp.Compare(a.code, b.code), cmp.Compare(b.side, a.side),
			cmp.Compare(a.typ, b.typ), cmp.Compare(a.newType, b.newType), cmp.Compare(a.argument, b.argument), cmp.Compare(a.path, b.path), cmp.Compare(a.rule, b.rule), cmp.Compare(a.possible, b.possible), cmp.Compare(a.detail, b.detail))
	})
	findings, unanswered := 0, 0
	types := make(map[[2]string][]TypeCount) // by side and code
	for i, g := range groups {
		c := r.groups[g]
		sorting.Func(c.refs, func(a, b Reference) int {
			return cmp.Or(cmp.Compare(a.Folder, b.Folder), cmp.Compare(a.Old, b.Old), cmp.Compare(a.New, b.New))
		})
		if g.class == notSupplied {
			key := [2]string{g.side, g.code}
			types[key] = append(types[key], TypeCount{g.typ, c.count})
			if last := len(out.private.Gaps) - 1; last >= 0 && out.private.Gaps[last].Side == g.side && out.private.Gaps[last].Code == g.code {
				out.private.Gaps[last].Resources = append(out.private.Gaps[last].Resources, c.refs...)
			} else if r.private {
				out.private.Gaps = append(out.private.Gaps, PrivateGap{g.side, g.code, c.refs})
			}
			continue
		}
		about := explain(&g)
		if r.private {
			out.private.Findings = append(out.private.Findings, PrivateFinding{i + 1, g.code, c.refs})
		}
		if g.class == notCompared {
			open := c.unplanned()
			unanswered += open
			out.Unsupported = append(out.Unsupported, Comparison{Number: i + 1, Code: g.code, Type: g.typ, Argument: g.argument, Path: g.path,
				Resources: c.count, WithoutPlan: open, Meaning: about.text, Action: about.action})
			continue
		}
		findings++
		f := Finding{Number: i + 1, Code: g.code, Side: g.side, Effect: g.effect, Type: g.typ, NewType: g.newType, Argument: g.argument, Path: g.path,
			Rule: g.rule, Possible: g.possible, Detail: g.detail, Resources: c.count, References: c.dependents, Meaning: about.text, Action: about.action}
		if g.class == fromPlan {
			out.Planned.Findings = append(out.Planned.Findings, f)
		} else {
			f.WithoutPlan = c.unplanned()
			out.Inferred.Findings = append(out.Inferred.Findings, f)
		}
	}
	for i := range r.old.objects {
		if o := &r.old.objects[i]; !o.deposed {
			out.Coverage.Resources++
			if o.planned {
				out.Coverage.Planned++
			}
		}
	}
	for _, s := range []*side{r.old, r.new} {
		for code, n := range s.gaps {
			about := gapCodes[code]
			out.Evidence = append(out.Evidence, Gap{s.name, code, n, types[[2]string{s.name, code}], about.text, about.action})
		}
		for p := range s.providers {
			if name := publicProvider(p.source); name != "" {
				r.version(s.name, name, p.version)
			}
		}
	}
	sorting.Func(out.Evidence, func(a, b Gap) int { return cmp.Or(cmp.Compare(b.Side, a.Side), cmp.Compare(a.Code, b.Code)) })
	for v := range r.versions {
		out.Versions = append(out.Versions, v)
	}
	sorting.Func(out.Versions, compareVersions)
	for _, s := range []struct {
		*Counts
		*side
	}{{&out.Old, r.old}, {&out.New, r.new}} {
		*s.Counts = Counts{Resources: max(len(s.objects), s.declared), States: s.states, Configurations: s.files, Manifests: s.manifests}
	}
	switch {
	case len(out.Evidence) != 0 || unanswered != 0:
		out.Result = Incomplete
	case findings != 0:
		out.Result = Findings
	default:
		out.Result = NoFindings
	}
	return out
}

// RenderPrivate writes the addresses.
func (r *Report) RenderPrivate(w io.Writer) error { return encode(w, r.private) }

func encode(w io.Writer, value any) error {
	return jsonv2.MarshalEncode(jsontext.NewEncoder(w, json.DefaultOptionsV1()), value)
}

func (r *Report) Render(w io.Writer, format string) error {
	if err := document.CheckFormat(format); err != nil {
		return err
	}
	if format == "json" {
		return encode(w, r)
	}
	out := bufio.NewWriter(w)
	const title = "Upgrade review"
	d := &document.Document{Writer: out, HTML: format == "html", Items: 50}
	if d.HTML {
		d.Items = 1000
		document.Page{Title: title, Lead: []string{r.verdict(), r.Notice}}.Begin(d)
	} else {
		fmt.Fprintf(d, "# %s\n\n**%s**\n\n%s\n", title, r.verdict(), r.Notice)
	}
	r.write(d)
	if d.HTML {
		d.End()
		fmt.Fprint(d, "</main>\n</body>\n</html>\n")
	}
	return out.Flush()
}

func (r *Report) verdict() string {
	planned := "no plan"
	if r.Planned != nil {
		planned = strconv.Itoa(len(r.Planned.Findings)) + " planned"
	}
	s := fmt.Sprintf("Result: %s. Findings: %s, %d inferred.", document.Token(r.Result), planned, len(r.Inferred.Findings))
	if r.Result == Incomplete {
		s += " Evidence is incomplete, so more can change."
	}
	return s
}

func (r *Report) write(d *document.Document) {
	d.Heading("Planned by Terraform or OpenTofu")
	if r.Planned == nil {
		d.Paragraph("No readable plan was supplied.")
	} else {
		r.Planned.write(d, "The plan has no change that this review reports.")
	}
	d.Heading("Inferred from files")
	d.Paragraph("These effects are guesses about applying the new configuration to the old state. " +
		fmt.Sprintf("Plans cover %d of %d old resources. For those, the plan decides.", r.Coverage.Planned, r.Coverage.Resources))
	r.Inferred.write(d, "The files show no difference that this review reports.")
	document.Section(d, "Not comparable from files", r.Unsupported, func(c Comparison) string {
		about := cmp.Or(document.Token(c.Type), "unlisted type")
		if name := cmp.Or(c.Path, c.Argument); name != "" {
			about += ", argument " + document.Token(name)
		}
		return fmt.Sprintf("%s: %s (number %d, resources %d, without a plan %d). %s %s", document.Token(c.Code), about, c.Number, c.Resources, c.WithoutPlan, c.Meaning, c.Action)
	})
	document.Section(d, "Incomplete evidence", r.Evidence, func(g Gap) string {
		about := ""
		for i, t := range g.Types {
			if i == 10 {
				about += fmt.Sprintf(", and %d more types", len(g.Types)-i)
				break
			}
			if about != "" {
				about += ", "
			}
			about += fmt.Sprintf("%s %d", cmp.Or(document.Token(t.Type), "unlisted type"), t.Resources)
		}
		if about != "" {
			about = " In: " + about + "."
		}
		return fmt.Sprintf("%s: %s (%d). %s %s%s", document.Token(g.Side), document.Token(g.Code), g.Count, g.Meaning, g.Action, about)
	})
	document.Section(d, "Limits", r.Limits, func(l Limit) string { return document.Token(l.Code) + ". " + l.Text })
	d.Heading("Inputs")
	var rows [][]string
	for _, row := range []struct {
		name string
		Counts
	}{{"old", r.Old}, {"new", r.New}} {
		rows = append(rows, []string{row.name, strconv.Itoa(row.Resources), strconv.Itoa(row.States), strconv.Itoa(row.Configurations), strconv.Itoa(row.Manifests)})
	}
	d.Table("Inputs of each side", []string{"Side", "Resources", "States", "Configuration files", "Manifests"}, rows)
	if r.Declared != 0 {
		d.Note(fmt.Sprintf("Changes that moved and removed blocks already describe: %d.", r.Declared))
	}
	if r.Unequal != 0 {
		d.Note(fmt.Sprintf("Matched resources with other attributes in state: %d. Only a plan shows what that means.", r.Unequal))
	}
	document.Section(d, "Versions", r.versions(), func(v Version) string {
		// Constraints can have "~>", which Token would hide.
		return fmt.Sprintf("%s: %s %s", document.Token(v.Side), document.Token(v.Tool), v.Version)
	})
}

// versions says explicitly that the version of Terraformer is not known.
func (r *Report) versions() []Version {
	list := slices.Clone(r.Versions)
	for _, side := range []string{"old", "new"} {
		if !slices.ContainsFunc(list, func(v Version) bool { return v.Side == side && v.Tool == "terraformer" }) {
			list = append(list, Version{side, "terraformer", "unknown"})
		}
	}
	sorting.Func(list, compareVersions)
	return list
}

func (s *Section) write(d *document.Document, none string) {
	if len(s.Findings) == 0 {
		d.Paragraph(none)
		return
	}
	rows := make([][]string, 0, min(len(s.Findings), d.Items))
	var advice []string
	for _, f := range s.Findings[:cap(rows)] {
		about := cmp.Or(document.Token(f.Type), "unlisted type")
		if f.NewType != "" {
			about += " to " + document.Token(f.NewType)
		}
		if name := cmp.Or(f.Path, f.Argument); name != "" {
			about += ", argument " + document.Token(name)
		}
		why := document.Token(f.Rule)
		if f.Possible != "" {
			why += ", possibly " + document.Token(f.Possible)
		}
		if f.Detail != "" {
			if why != "" {
				why += ": "
			}
			why += f.Detail
		}
		code := document.Token(f.Code)
		if f.Side == "new" {
			code += " (new)"
		}
		rows = append(rows, []string{strconv.Itoa(f.Number), code, document.Token(f.Effect), about, strconv.Itoa(f.Resources), strconv.Itoa(f.References), why})
		name := f.Code
		if f.Meaning != codes[f.Code].text && f.Rule != "" {
			name += " (" + document.Token(f.Rule) + ")"
		}
		if text := name + ". " + f.Meaning + " " + f.Action; !contains(advice, text) {
			advice = append(advice, text)
		}
	}
	d.Table("Findings", []string{"Number", "Finding", "Effect", "Type", "Resources", "References", "Reason"}, rows)
	if more := len(s.Findings) - len(rows); more > 0 {
		d.Note(fmt.Sprintf("%d more findings in the JSON report.", more))
	}
	if d.HTML {
		d.Paragraph("What to do:")
	} else {
		d.Note("What to do:")
		fmt.Fprintln(d)
	}
	d.Bullets(len(advice), func(i int) string { return advice[i] })
}
