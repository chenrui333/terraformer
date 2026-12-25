// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"fmt"
	"testing"
)

func TestSeededStateKeys(t *testing.T) {
	const policy = "arn:aws:iam::aws:policy/team/Audit"
	const role = "aws_iam_group_policy_attachment"
	const record = "aws_route53_record"
	for _, tc := range []struct{ kind, id, owner, set, want string }{
		{role, "team/" + policy, "team", "", "team/" + policy},
		{role, "other/" + policy, "team", "", ""},
		{record, "Z123_api.example.org._A_", "api.example.org", "", "Z123/api.example.org/A"},
		{record, "Z123_api.example.org._A_blue", "api.example.org", "blue", memberKey("Z123/api.example.org/A", "blue")},
		{record, "Z123_api.example.org._A_green", "api.example.org", "blue", ""},
	} {
		t.Run(tc.id, func(t *testing.T) {
			var i instance
			i.Attributes.ID = tc.id
			i.Attributes.Name = tc.owner
			raw := fmt.Sprintf(`{"attributes":{"group":%q,"policy_arn":%q,"zone_id":"Z123","type":"A","fqdn":%q,"set_identifier":%q}}`, tc.owner, policy, tc.owner, tc.set)
			partition := "aws"
			got, err := i.stateKey([]byte(raw), tc.kind, scope{Account: "111111111111", Region: "global"}, &partition)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q, %v; expected %q", got, err, tc.want)
			}
		})
	}
}
