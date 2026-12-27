// SPDX-License-Identifier: Apache-2.0

package review

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// newMove describes a move in which one of two resources has a new owner.
// An address outside the inventories depends on each side.
func newMove(t *testing.T, day string) evidence {
	e := newEvidence(t, day)
	e.write("canary-left.json", snapshot(leftAccount, day, leftVPC, "vpc-33333333"))
	e.write("canary-left.tfstate", state("left", leftVPC, "vpc-33333333"))
	return e
}

func plan(t *testing.T, args ...string) planned {
	t.Helper()
	return decodeReport(t, run(t, 0, append([]string{"assess", "--as-of", asOf, "--manifest"}, args...)...))
}

func TestPlanAnswersTheReviewer(t *testing.T) {
	old, now := newMove(t, "2027-03-09"), newMove(t, "2027-03-10")
	old.write("canary-right.tfstate", state("right"))
	private := filepath.Join(now.dir, "canary-previous.json")
	before := plan(t, old.manifest(nil), "--private-report", private)
	if before.Plan.Before != nil || before.Plan.Ownership != nil {
		t.Errorf("compared with nothing: %+v", before.Plan)
	}
	d := decision("aws/" + leftAccount + "/us-east-1/aws_vpc/vpc-33333333")
	d["expires"] = "2027-03-20"
	now.write("canary-policy.json", object{"version": 1, "declarations": []object{d}})
	path := now.manifest(func(m, a, b object) {
		previous(m, a, b)
		m["policy"] = "canary-policy.json"
	})
	r := plan(t, path)
	p := &r.Plan
	if p.Before.DestinationOwned != 0 || p.Before.Remaining != 2 || p.Now.DestinationOwned != 1 || p.Now.SourceManaged != 2 || p.Now.Resources != 2 {
		t.Errorf("before %+v, now %+v", p.Before, p.Now)
	}
	if len(*p.Ownership) != 1 || (*p.Ownership)[0].Before != "none" || (*p.Ownership)[0].After != "destination" {
		t.Errorf("%+v", *p.Ownership)
	}
	text := run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", "markdown")
	for _, line := range []string{
		"| What does the source still manage? | 2 of 2 resources |",
		"| What already has a destination owner? | 1 of 2 resources |",
		"| Which decisions expire soon? | 1 within 14 days; 0 already expired |",
		"; 1 ownership change |",
		"| With a destination owner | 0 | 1 | +1 |",
		"## Ownership changes\n\n- destination node 1 aws_vpc: none to destination\n",
	} {
		if !strings.Contains(text, line) {
			t.Errorf("no %q in\n%s", line, text)
		}
	}
}

// A decision on the other side of an incomplete scan must not look conclusive.
func TestPlanAdmitsMissingEvidence(t *testing.T) {
	e := newMove(t, "2027-03-10")
	s := snapshot(rightAccount, "2027-03-10")
	s["collections"].([]object)[0]["status"] = "denied"
	e.write("canary-right.json", s)
	p := plan(t, e.manifest(nil)).Plan
	if p.EvidenceComplete {
		t.Error("claims complete evidence")
	}
	for _, r := range p.Resources {
		if r.Status != "remaining" || !slices.Contains(r.Coordination, "replacement_not_observed") || slices.Contains(r.Retirement, "no_replacement") {
			t.Errorf("an unread destination looks empty: %+v", r)
		}
	}
}

func TestPageIsSelfContained(t *testing.T) {
	old, now := newMove(t, "2027-03-09"), newMove(t, "2027-03-10")
	private := filepath.Join(now.dir, "canary-previous.json")
	plan(t, old.manifest(nil), "--private-report", private)
	path := now.manifest(previous)
	page := run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", "html")
	if !strings.HasPrefix(page, "<!doctype html>\n<html lang=\"en\">") || !strings.HasSuffix(page, "</html>\n") || strings.Contains(page, "<!--") {
		t.Error("incomplete page")
	}
	between := func(open, end string) string {
		_, rest, found := strings.Cut(page, open)
		text, _, closed := strings.Cut(rest, end)
		if !found || !closed {
			t.Fatalf("no %s", open)
		}
		return text
	}
	policy := between(`<meta http-equiv="Content-Security-Policy" content="`, `"`)
	if !strings.HasPrefix(policy, "default-src 'none'; ") || strings.Contains(policy, "unsafe") {
		t.Error(policy)
	}
	for name, text := range map[string]string{"style": between("<style>", "</style>"), "script": between("<script>", "</script>")} {
		sum := sha256.Sum256([]byte(text))
		if want := name + "-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"; !strings.Contains(policy, want) {
			t.Errorf("%s would not run: %s", name, policy)
		}
	}
	for _, pattern := range []string{`(?i)https?:`, `(?i)\ssrc=`, `(?i)url\(`, `(?i)@import`, `(?i)\bfetch\(`, `XMLHttpRequest`, `WebSocket`, `sendBeacon`, `innerHTML`, `href="[^#]`} {
		if found := regexp.MustCompile(pattern).FindString(page); found != "" {
			t.Errorf("page contains %q", found)
		}
	}
	data := between(`<script type="application/json" id="data">`, "</script>")
	var table struct {
		Sides []struct{ Rows, Verified, Inferred []int }
		Words struct {
			Types    []string
			Compared bool
		}
	}
	if err := json.Unmarshal([]byte(data), &table); err != nil {
		t.Fatal(err)
	}
	const width = 15
	if len(table.Sides) != 2 || len(table.Sides[0].Rows) != 2*width || len(table.Sides[1].Rows) != width || !slices.Equal(table.Words.Types, []string{"aws_vpc"}) || !table.Words.Compared {
		t.Errorf("%s", data)
	}
}

// Whatever the evidence shows, the words must not read as permission.
func TestReportsNeverPermitAnything(t *testing.T) {
	e := newEvidence(t, "2027-03-10")
	path := e.manifest(nil)
	// Nothing at all is held back here, the strongest temptation to say so.
	if p := plan(t, path).Plan; p.Now.RetirementBlocked != 0 || !p.EvidenceComplete {
		t.Fatalf("%+v", p.Now)
	}
	policy := regexp.MustCompile(`content="default-src[^"]*"`)
	for _, format := range []string{"json", "markdown", "html"} {
		out := strings.ToLower(policy.ReplaceAllString(run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", format), ""))
		for _, claim := range []string{"safe", "ready to", "approved", "can be deleted", "can be retired", "can be applied", "no blockers", "go ahead"} {
			if strings.Contains(out, claim) {
				t.Errorf("%s output claims %q", format, claim)
			}
		}
		if format != "json" && !strings.Contains(out, "does not authorize a migration, deletion or state change") {
			t.Errorf("%s output lacks the notice", format)
		}
		if format != "json" && !strings.Contains(out, "retire consumers before what they need. a resource that is not held back still needs a person") {
			t.Errorf("%s output does not say what is left to check", format)
		}
	}
}
