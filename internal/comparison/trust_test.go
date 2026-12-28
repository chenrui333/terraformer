// SPDX-License-Identifier: Apache-2.0

package comparison

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestTrustPrincipalProjection(t *testing.T) {
	const snapshot = `{"version":1,"provider":"aws","account":"111111111111","region":"global","collections":[{"type":"aws_iam_role","status":"complete","resources":[{"id":"app","ownership":"account","dependencies":[%q]%s},{"id":"peer","ownership":"account"}]}]}`
	const link = `,"links":[{"relation":"trust_principal","type":%q,"id":%q,"account":%q,"region":"global"}]`
	const foreign = "arn:aws:iam::999999999999:role/team/ci"
	const oidc = "arn:aws:iam::111111111111:oidc-provider/example.org"
	for _, tc := range []struct{ name, principal, kind, id, account string }{
		{"cross-account", foreign, "aws_iam_role", "ci", "999999999999"},
		{"local", "arn:aws:iam::111111111111:role/peer", "aws_iam_role", "peer", "111111111111"},
		{"oidc", oidc, "aws_iam_openid_connect_provider", oidc, "111111111111"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projection := fmt.Sprintf(link, tc.kind, tc.id, tc.account)
			current := fmt.Sprintf(snapshot, tc.principal, projection)
			if tc.name == "local" {
				inherited := strings.Replace(current, `,"account":"111111111111","region":"global"}]`, `}]`, 1)
				r, err := Compare(strings.NewReader(inherited), strings.NewReader(current), nil)
				if err != nil || len(r.Findings) != 0 {
					t.Errorf("inherited scope: %+v %v", r.Findings, err)
				}
			}
			for _, before := range []string{current, fmt.Sprintf(snapshot, tc.principal, "")} {
				r, err := Compare(strings.NewReader(before), strings.NewReader(current), nil)
				if err != nil || len(r.Findings) != 0 || r.Compared != 2 {
					t.Errorf("unchanged: %+v %v", r, err)
				}
			}
			changed := fmt.Sprintf(snapshot, "arn:aws:iam::999999999999:role/other/ci", fmt.Sprintf(link, "aws_iam_role", "ci", "999999999999"))
			r, err := Compare(strings.NewReader(current), strings.NewReader(changed), nil)
			if err != nil || len(r.Findings) != 1 || r.Findings[0].Kind != "drift" || r.Findings[0].Field != "trusted_principals" {
				t.Errorf("changed: %+v %v", r, err)
			}
			inconsistent := fmt.Sprintf(snapshot, "*", projection)
			r, err = Compare(strings.NewReader(inconsistent), strings.NewReader(inconsistent), nil)
			if err != nil || len(r.Findings) == 0 {
				t.Errorf("unbacked link appeared clean: %+v %v", r, err)
			}
		})
	}
}

// A role that already trusted the new principal keeps the same trust, although
// the mapping also uses that principal as the counterpart of an old one.
func TestIdenticalPrincipalNeedsNoMapping(t *testing.T) {
	const before, after = "arn:aws:iam::111111111111:role/app", "arn:aws:iam::222222222222:role/app"
	for _, tc := range []struct {
		name        string
		left, right []string
		drift       bool
	}{
		{"both trust the new one", []string{after}, []string{after}, false},
		{"mapped", []string{before}, []string{after}, false},
		{"mapped beside an identical one", []string{before, "ec2.amazonaws.com"}, []string{"ec2.amazonaws.com", after}, false},
		{"old one dropped", []string{before, after}, []string{after}, true},
		{"reversed", []string{after}, []string{before}, true},
	} {
		role := func(account string, principals []string) inventory.Snapshot {
			return inventory.Snapshot{Version: 1, Provider: "aws", Account: account, Region: "global", Collections: []inventory.Collection{
				{Type: "aws_iam_role", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "reader", Ownership: "account",
					Config: map[string]string{"path": "/", "max_session_seconds": "3600"}, Dependencies: principals}}}}}
		}
		rules := `{"left":{"account":"111111111111","region":"global"},"right":{"account":"222222222222","region":"global"},"pairs":[
			{"logical_id":"reader","type":"aws_iam_role","left":"reader","right":"reader"},
			{"logical_id":"app","type":"principal","left":"` + before + `","right":"` + after + `"}]}`
		r, err := CompareSnapshots(role("111111111111", tc.left), role("222222222222", tc.right), strings.NewReader(rules))
		if err != nil {
			t.Fatal(err)
		}
		if drift := len(r.Findings) > 0; drift != tc.drift {
			t.Errorf("%s: %+v", tc.name, r.Findings)
		}
	}
}
