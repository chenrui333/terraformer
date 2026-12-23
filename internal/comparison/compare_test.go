// SPDX-License-Identifier: Apache-2.0

package comparison

import (
	"io"
	"strings"
	"testing"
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
		roleMap + `{}`,
	} {
		if _, err := Compare(strings.NewReader(roles), strings.NewReader(right), strings.NewReader(bad)); err == nil {
			t.Errorf("accepted unsafe mapping %s", bad)
		}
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
