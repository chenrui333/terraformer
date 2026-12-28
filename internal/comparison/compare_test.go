// SPDX-License-Identifier: Apache-2.0

package comparison

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const roles = `{"version":1,"provider":"aws","account":"111111111111","region":"global","collections":[{"type":"aws_iam_role","status":"complete","resources":[{"id":"app","ownership":"account","dependencies":["arn:aws:iam::111111111111:root","ec2.amazonaws.com"],"config":{"max_session_seconds":"3600"}}]}]}`
const roleMap = `{"left":{"account":"111111111111","region":"global"},"right":{"account":"222222222222","region":"global"},"pairs":[{"logical_id":"app","type":"aws_iam_role","left":"app","right":"app","expected":[{"field":"max_session_seconds","left":"3600","right":"7200"}]},{"logical_id":"root","type":"principal","left":"arn:aws:iam::111111111111:root","right":"arn:aws:iam::222222222222:root"}]}`

func compareJSON(t *testing.T, left, right, rules string) Report {
	t.Helper()
	var input io.Reader
	if rules != "" {
		input = strings.NewReader(rules)
	}
	report, err := Compare(strings.NewReader(left), strings.NewReader(right), input)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestCompareSnapshotsReusesNormalizedInputs(t *testing.T) {
	read := func(input string) inventory.Snapshot {
		t.Helper()
		s, err := inventory.Read(strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	rightJSON := strings.NewReplacer("111111111111", "222222222222", "3600", "7200").Replace(roles)
	left, right := read(roles), read(rightJSON)
	if _, err := CompareSnapshots(right, left, strings.NewReader(roleMap)); err == nil {
		t.Fatal("reversed comparison accepted directional mapping")
	}
	r, err := CompareSnapshots(left, right, strings.NewReader(roleMap))
	if err != nil || r.Compared != 1 || len(r.Findings) != 1 || r.Findings[0].Kind != "expected" {
		t.Fatalf("mapped comparison: %+v, %v", r, err)
	}
	r, err = CompareSnapshots(left, right, nil)
	if err != nil || r.Compared != 0 || len(r.Findings) != 2 || r.Findings[0].Kind != "ambiguous" {
		t.Fatalf("unmapped comparison inherited cross-account matches: %+v, %v", r, err)
	}
	if !reflect.DeepEqual(left, read(roles)) || !reflect.DeepEqual(right, read(rightJSON)) {
		t.Fatal("comparison modified normalized inputs")
	}
}

func TestRoleRelationships(t *testing.T) {
	right := strings.ReplaceAll(roles, "111111111111", "222222222222")
	if r := compareJSON(t, roles, right, ""); r.Compared != 0 || len(r.Findings) != 2 || r.Findings[0].Kind != "ambiguous" {
		t.Fatalf("role name matched across accounts: %+v", r)
	}
	right = strings.Replace(right, "3600", "7200", 1)
	if r := compareJSON(t, roles, right, roleMap); r.Compared != 1 || len(r.Findings) != 1 || r.Findings[0].Kind != "expected" {
		t.Fatalf("mapped relationship: %+v", r)
	}
	right = strings.Replace(right, "7200", "9000", 1)
	right = strings.Replace(right, "ec2.amazonaws.com", "lambda.amazonaws.com", 1)
	r := compareJSON(t, roles, right, roleMap)
	if len(r.Findings) != 2 || r.Findings[0].Kind != "drift" || r.Findings[1].Kind != "drift" || r.Findings[1].Field != "trusted_principals" {
		t.Fatalf("unexpected relationship or stale exception hidden: %+v", r)
	}
}

func TestRejectAmbiguousRules(t *testing.T) {
	right := strings.ReplaceAll(roles, "111111111111", "222222222222")
	for _, bad := range []string{
		strings.Replace(roleMap, "global", "us-east-1", 1),
		strings.Replace(roleMap, `"logical_id":"root"`, `"logical_id":"app"`, 1),
		strings.Replace(roleMap, `"pairs":[`, `"pairs":[{"logical_id":"extra","type":"aws_iam_role","left":"other","right":"app"},`, 1),
		strings.Replace(roleMap, "max_session_seconds", "secret", 1),
		strings.Replace(roleMap, "max_session_seconds", "trusted_principals", 1),
		strings.Replace(roleMap, `"field":"max_session_seconds"`, `"field":"path","fi\u0065ld":"max_session_seconds"`, 1),
		strings.Replace(roleMap, `"right":"7200"`, `"Right":"9999","right":"7200"`, 1),
		strings.Replace(roleMap, `"left":"app"`, `"left":" app"`, 1),
		strings.Replace(roleMap, `"type":"principal"`, `"type":"aws_vpc"`, 1),
		strings.Replace(roleMap, `"pairs":[`, `"pairs":[{"logical_id":"extra","type":"aws_iam_role","left":"app","right":"other"},`, 1),
		roleMap + `{}`,
	} {
		_, err := Compare(strings.NewReader(roles), strings.NewReader(right), strings.NewReader(bad))
		var marker interface{ InvalidMapping() }
		if !errors.As(err, &marker) {
			t.Errorf("want invalid mapping error for %s, got %v", bad, err)
		}
	}
}

func TestDirectionalExpectations(t *testing.T) {
	right := strings.ReplaceAll(roles, "111111111111", "222222222222")
	right = strings.Replace(right, "3600", "7200", 1)
	if _, err := Compare(strings.NewReader(right), strings.NewReader(roles), strings.NewReader(roleMap)); err == nil {
		t.Fatal("accepted reversed scopes")
	}
	for _, tc := range []struct{ name, left, right, want string }{
		{"reversed values", strings.Replace(roles, "3600", "7200", 1), strings.Replace(right, "7200", "3600", 1), "drift"},
		{"missing", strings.Replace(roles, `"max_session_seconds":"3600"`, "", 1), right, "unknown"},
		{"empty", strings.Replace(roles, "3600", "", 1), right, "unknown"},
		{"null", strings.Replace(roles, `"3600"`, "null", 1), right, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := compareJSON(t, tc.left, tc.right, roleMap)
			if len(r.Findings) != 1 || r.Findings[0].Kind != tc.want || r.Findings[0].Field != "max_session_seconds" {
				t.Fatalf("unexpected finding: %+v", r)
			}
		})
	}
}

func TestExpectationNeedsEvidenceOnBothSides(t *testing.T) {
	left := strings.Replace(roles, `"max_session_seconds":"3600"`, "", 1)
	right := strings.ReplaceAll(left, "111111111111", "222222222222")
	r := compareJSON(t, left, right, roleMap)
	if len(r.Findings) != 1 || r.Findings[0].Field != "max_session_seconds" || r.Findings[0].Kind != "unknown" ||
		r.Migration[0].Readiness != "incomplete" || r.Migration[0].Configuration != (Parity{Unknown: 1, Unobserved: 1}) {
		t.Fatalf("missing expected observations silently skipped: %+v", r)
	}
}

func TestDuplicateSnapshotIDsRejected(t *testing.T) {
	duplicate := strings.Replace(roles, `"resources":[`, `"resources":[{"id":"app","ownership":"account"},`, 1)
	for _, inputs := range [][2]string{{duplicate, roles}, {roles, duplicate}} {
		if _, err := Compare(strings.NewReader(inputs[0]), strings.NewReader(inputs[1]), nil); err == nil {
			t.Fatal("duplicate ID shadowed an observed role")
		}
	}
}

const subnetOnly = `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[{"type":"aws_subnet","status":"complete","resources":[{"id":"app","ownership":"account","dependencies":["net"]}]}]}`

const subnetPairs = `{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"222222222222","region":"us-east-1"},"pairs":[{"logical_id":"app","type":"aws_subnet","left":"app","right":"app"},{"logical_id":"network","type":"aws_vpc","left":"net","right":"net"}]}`

func TestUnresolvedReferences(t *testing.T) {
	const network = `,{"type":"aws_vpc","status":"complete","resources":[{"id":"net","ownership":"account"}]}`
	full := strings.TrimSuffix(subnetOnly, "]}") + network + "]}"

	for _, tc := range []struct{ name, right, want string }{
		{"not collected", subnetOnly, "unknown"},
		{"partial with matching row", strings.Replace(full, `"aws_vpc","status":"complete"`, `"aws_vpc","status":"incomplete"`, 1), "unknown"},
		{"wrong target", strings.Replace(full, `"id":"net"`, `"id":"other"`, 1), "ambiguous"},
		{"missing VPC edge", strings.Replace(full, `["net"]`, `[]`, 1), "unknown"},
		{"multiple VPCs", strings.Replace(full, `["net"]`, `["net","net"]`, 1), "ambiguous"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := compareJSON(t, full, tc.right, "")
			if len(r.Findings) == 0 || r.Findings[0].Type != "aws_subnet" || r.Findings[0].Field != "dependencies" || r.Findings[0].Kind != tc.want {
				t.Fatalf("unresolved VPC relationship: %+v", r)
			}
		})
	}
	right := strings.Replace(subnetOnly, "111111111111", "222222222222", 1)
	r := compareJSON(t, subnetOnly, right, subnetPairs)
	if r.Compared != 1 || len(r.Findings) != 2 || r.Findings[0].Kind != "unknown" || r.Findings[0].Field != "dependencies" || r.Findings[1].Field != "coverage" {
		t.Fatalf("mapping substituted for observations: %+v", r)
	}
	if _, err := Compare(strings.NewReader(subnetOnly), strings.NewReader(roles), nil); err == nil {
		t.Fatal("compared regional with global scope")
	}
}

func TestMappedIdentityDoesNotOverrideMissingTarget(t *testing.T) {
	left := strings.TrimSuffix(subnetOnly, "]}") + `,{"type":"aws_vpc","status":"complete","resources":[]}]}`
	right := strings.Replace(left, "111111111111", "222222222222", 1)
	r := compareJSON(t, left, right, subnetPairs)
	if r.Compared != 1 || len(r.Findings) != 2 || r.Findings[0].Kind != "ambiguous" || r.Findings[0].Field != "dependencies" || r.Findings[1].Kind != "unknown" {
		t.Fatalf("accepted dangling mapped edges: %+v", r)
	}
}

func TestReservedDependencyRequiresMapping(t *testing.T) {
	left := strings.TrimSuffix(subnetOnly, "]}") + `,{"type":"aws_vpc","status":"complete","resources":[{"id":"net","ownership":"account"}]}]}`
	right := strings.Replace(left, `"id":"net"`, `"id":"other","ownership":"account"},{"id":"net"`, 1)
	pairs := strings.NewReplacer("222222222222", "111111111111", `"right":"net"`, `"right":"other"`).Replace(subnetPairs)
	r := compareJSON(t, left, right, pairs)
	if len(r.Findings) != 2 || r.Findings[0].Kind != "ambiguous" || r.Findings[0].Field != "dependencies" || r.Findings[1].Kind != "ambiguous" {
		t.Fatalf("inferred identity from a reserved VPC ID: %+v", r)
	}
}

func TestCanonicalPositions(t *testing.T) {
	const a = `{"id":"a","ownership":"account"}`
	const z = `{"id":"z","ownership":"account"}`
	snapshot := func(rows string) string {
		return strings.Replace(roles, `"resources":[`, `"resources":[`+rows+`,`, 1)
	}
	first := compareJSON(t, snapshot(z+","+a), roles, "")
	second := compareJSON(t, snapshot(a+","+z), roles, "")
	if !reflect.DeepEqual(first, second) || len(first.Findings) != 2 || first.Findings[0].Left != 1 || first.Findings[1].Left != 3 {
		t.Fatalf("unstable positions: %+v / %+v", first, second)
	}
}

func TestIncompleteNeverImpliesAbsence(t *testing.T) {
	empty := strings.Split(roles, `"resources":`)[0] + `"resources":[]}]}`
	for _, status := range []string{"incomplete", "denied", "unavailable", "complete"} {
		right := strings.Replace(empty, "complete", status, 1)
		want := "unknown"
		if status == "complete" {
			want = "drift"
		}
		if r := compareJSON(t, roles, right, ""); len(r.Findings) != 1 || r.Findings[0].Kind != want {
			t.Errorf("%s: %+v", status, r)
		}
	}
}

func TestDependencyMapping(t *testing.T) {
	const db = `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[{"type":"aws_db_instance","status":"complete","resources":[{"id":"db-A","ownership":"external","dependencies":["blue"]}]},{"type":"aws_rds_cluster","status":"complete","resources":[{"id":"blue","ownership":"account"},{"id":"other","ownership":"account"}]}]}`
	const pairs = `{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"222222222222","region":"us-east-1"},"pairs":[{"logical_id":"reader","type":"aws_db_instance","left":"db-A","right":"db-B"},{"logical_id":"cluster","type":"aws_rds_cluster","left":"blue","right":"green"},{"logical_id":"another","type":"aws_rds_cluster","left":"other","right":"other"}]}`
	right := strings.NewReplacer("111111111111", "222222222222", "db-A", "db-B", "blue", "green").Replace(db)
	if r := compareJSON(t, db, right, pairs); r.Compared != 3 || len(r.Findings) != 0 {
		t.Fatalf("mapped cluster: %+v", r)
	}
	for target, want := range map[string]string{"other": "drift", "unmapped": "ambiguous"} {
		r := compareJSON(t, db, strings.Replace(right, "green", target, 1), pairs)
		if len(r.Findings) != 1 || r.Findings[0].Kind != want || r.Findings[0].Field != "dependencies" {
			t.Errorf("%s: %+v", target, r)
		}
	}
}

// One function can replace another during a scan without changing the count on
// which Lambda's coverage rests, and EC2 hides the snapshots of its services.
func TestPartialCoverageDoesNotProveAbsence(t *testing.T) {
	for kind, id := range map[string]string{"aws_lambda_function_url": "web", "aws_ebs_snapshot": "snap-0123456789abcdef0"} {
		scan := `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[{"type":"` + kind + `","status":"complete","resources":[%s]}]}`
		full, empty := strings.Replace(scan, "%s", `{"id":"`+id+`","ownership":"account"}`, 1), strings.Replace(scan, "%s", "", 1)
		pair := `{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"111111111111","region":"us-east-1"},"pairs":[{"logical_id":"web","type":"` + kind + `","left":"` + id + `","right":"` + id + `"}]}`
		for _, tc := range []struct{ name, left, right, rules string }{
			{"left only", full, empty, ""}, {"right only", empty, full, ""}, {"mapped", full, empty, pair},
		} {
			r := compareJSON(t, tc.left, tc.right, tc.rules)
			if len(r.Findings) != 1 || r.Findings[0].Kind != "unknown" || r.Findings[0].Field != "presence" || r.Migration[0].Readiness != "incomplete" {
				t.Errorf("%s, %s: %+v", kind, tc.name, r)
			}
		}
	}
}
