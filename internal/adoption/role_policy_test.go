// SPDX-License-Identifier: Apache-2.0

package adoption

import "testing"

// IAM finds a role whatever the case of its name, but tells apart two inline
// policies that differ only in case. State keeps the configured spelling.
func TestRolePolicyNameCase(t *testing.T) {
	const kind = "aws_iam_role_policy"
	state := identityState(t, "", kind+` "attributes":{"id":"app:read","role":"app","name":"read"}`)
	for id, want := range map[string]string{"App:read": "managed", "App:Read": "unknown_ownership"} {
		row := identityRows(kind, id)
		row.Resources[0].Ownership = "unknown"
		r, err := CompareSnapshot(identitySnapshot(t, "global", row), []string{state}, []string{"1:aws:" + testAccount + ":global"}, nil, "")
		if err != nil || len(r.Findings) == 0 || r.Findings[0].Status != want {
			t.Fatalf("%s: want %s, got %+v, %v", id, want, r, err)
		}
		if absent := len(r.Findings) == 2 && r.Findings[1].Status == "absent"; absent == (want == "managed") {
			t.Errorf("%s: %+v", id, r.Findings)
		}
	}
}
