// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"bufio"
	_ "embed"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/document"
	"github.com/chenrui333/terraformer/internal/migration"
)

// The main element of the page. Its script reads only the data in the same page.
//
//go:embed page.html
var template string

const pageItems = 100 // bound of each static list; the table holds every resource

func (r *Report) page(w *bufio.Writer) error {
	_, script, _ := strings.Cut(template, "<script>")
	script, _, _ = strings.Cut(script, "</script>")
	rest := template
	until := func(marker string) {
		var text string
		text, rest, _ = strings.Cut(rest, "<!--"+marker+"-->")
		fmt.Fprint(w, text)
	}
	d := &document.Document{Writer: w, HTML: true, Items: pageItems}
	document.Page{Title: "Migration assessment", Skip: "<a class=\"skip\" href=\"#all-findings\">Skip to the findings</a> <a class=\"skip\" href=\"#resources\">Skip to the resources</a>\n", Script: script,
		Lead: []string{r.verdict(), notice}}.Begin(d)
	until("overview")
	if len(r.Gates) > 0 {
		d.Heading("Gates")
		r.gates(d)
	}
	r.overview(d)
	d.End()
	until("details")
	r.details(d)
	d.End()
	until("data")
	if err := r.data(w); err != nil {
		return err
	}
	_, err := w.WriteString(rest)
	return err
}

const (
	flagShared = 1 << iota
	flagNew
	flagRecurring
	flagResolved
	flagOwner
	flagBlocked
)

var (
	owners   = []string{"not_checked", "source", "destination", "both", "several", "none", "unknown"}
	statuses = append(statusNames[:], "in_destination")
)

// index numbers distinct strings in the order of their first appearance.
type index struct {
	numbers map[string]int
	list    []string
}

func (x *index) of(s string) int {
	i, ok := x.numbers[s]
	if !ok {
		i = len(x.list)
		x.numbers[s] = i
		x.list = append(x.list, s)
	}
	return i
}

// data writes numbers only, apart from the vocabulary that they refer to. A
// page with every resource of a large review must still open quickly.
func (r *Report) data(w *bufio.Writer) error {
	if r.current == nil || r.current.Destination == nil {
		return errors.New("no review to show")
	}
	types, services := index{numbers: map[string]int{}}, []string{}
	reasons := index{numbers: map[string]int{}}
	var line []byte
	number := func(n int) {
		if len(line) > 0 {
			line = append(line, ',')
		}
		line = strconv.AppendInt(line, int64(n), 10)
	}
	first := true
	flush := func() {
		if len(line) == 0 {
			return
		}
		if !first {
			fmt.Fprint(w, ",")
		}
		first = false
		fmt.Fprintf(w, "%s", line)
		line = line[:0]
	}
	fmt.Fprint(w, `{"sides":[`)
	for i, side := range []*migration.Report{r.current, r.current.Destination} {
		flags := r.flags(i == 1, len(side.Nodes))
		if i == 1 {
			fmt.Fprint(w, ",")
		}
		fmt.Fprint(w, `{"rows":[`)
		first = true
		for j := range side.Nodes {
			n := &side.Nodes[j]
			kind, service := describe(n)
			at := types.of(kind)
			if at == len(services) {
				services = append(services, service)
			}
			step, status, owner := migration.Step{}, 0, 0
			if i == 0 && j < len(r.steps) {
				step = r.steps[j]
				status = int(step.Status)
			} else if n.Item != 0 {
				status = len(statuses) - 1
			}
			if n.Item != 0 {
				var own *migration.Step
				if i == 0 {
					own = &step
				}
				name := ownerOf(n, own, r.lost.Owners[i])
				for owners[owner] != name {
					owner++
				}
			}
			if step.Shared {
				flags[j] |= flagShared
			}
			if n.Item != 0 && blocked(n) {
				flags[j] |= flagBlocked
			}
			for _, value := range [...]int{n.Number, at, status, owner, int(step.Wave), int(step.Confirmed), int(step.After), int(step.Group),
				int(step.Together), int(step.Counterpart), n.Dependents, reasons.of(strings.Join(n.Reasons, " ")),
				int(step.Coordinate), int(step.Retirement), int(flags[j])} {
				number(value)
			}
			flush()
		}
		for _, inferred := range []bool{false, true} {
			if inferred {
				fmt.Fprint(w, `],"inferred":[`)
			} else {
				fmt.Fprint(w, `],"verified":[`)
			}
			first = true
			// Several relations between two nodes follow each other. One that
			// was observed is enough to verify the dependency.
			for edges := side.Edges; len(edges) > 0; {
				run, guess := 0, true
				for run < len(edges) && edges[run].From == edges[0].From && edges[run].To == edges[0].To {
					guess = guess && edges[run].Inferred
					run++
				}
				if guess == inferred {
					number(edges[0].From)
					number(edges[0].To)
					flush()
				}
				edges = edges[run:]
			}
		}
		fmt.Fprint(w, "]}")
	}
	codes := make([][3]string, len(planCodes))
	for i, e := range explainPlan(r.current, r.lost) {
		codes[i] = [3]string{e.Code, e.Meaning, e.Action}
	}
	fmt.Fprint(w, `],"tracks":[`)
	first = true
	single := index{numbers: map[string]int{}}
	reviews := 1
	var tracks []Track
	if r.tracks != nil {
		tracks = r.tracks()
	}
	for i := range tracks {
		t := &tracks[i]
		side, kind, gone := 0, -1, 0
		if t.Side == "destination" {
			side = 1
		}
		if t.Type != "" {
			if kind = types.of(t.Type); kind == len(services) {
				services = append(services, t.Service)
			}
		}
		if t.SourceGone {
			gone = 1
		}
		reviews = max(reviews, t.Last)
		for _, value := range [...]int{side, t.Node, kind, single.of(t.Reason), slices.Index(findingStates, t.State), t.First, t.Last, t.Since, t.Changed, gone} {
			number(value)
		}
		flush()
	}
	if r.Progress != nil {
		reviews = len(r.Progress.Reviews)
	}
	fmt.Fprint(w, `],"words":`)
	if err := jsonv2.MarshalWrite(w, struct {
		Types    []string    `json:"types"`
		Services []string    `json:"services"`
		Reasons  []string    `json:"reasons"`
		Single   []string    `json:"single"`
		States   []string    `json:"states"`
		Reviews  int         `json:"reviews"`
		Owners   []string    `json:"owners"`
		Statuses []string    `json:"statuses"`
		Codes    [][3]string `json:"codes"`
		Compared bool        `json:"compared"`
	}{types.list, services, reasons.list, append([]string{}, single.list...), findingStates, reviews, owners, statuses, codes, r.New != nil}, jsontext.EscapeForHTML(true)); err != nil {
		return err
	}
	return w.WriteByte('}')
}

func (r *Report) flags(destination bool, count int) []uint8 {
	flags := make([]uint8, count)
	name := "source"
	if destination {
		name = "destination"
	}
	for _, list := range []struct {
		bucket *Bucket
		flag   uint8
	}{{r.New, flagNew}, {r.Recurring, flagRecurring}, {r.Resolved, flagResolved}} {
		if list.bucket == nil {
			continue
		}
		for _, i := range list.bucket.Items {
			if i.Side == name && i.Node != 0 {
				flags[i.Node-1] |= list.flag
			}
		}
	}
	if r.Plan.Ownership != nil {
		for _, t := range *r.Plan.Ownership {
			if t.Side == name {
				flags[t.Node-1] |= flagOwner
			}
		}
	}
	return flags
}
