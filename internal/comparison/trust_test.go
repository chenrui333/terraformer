// SPDX-License-Identifier: Apache-2.0

package comparison

import (
	"fmt"
	"strings"
	"testing"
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
