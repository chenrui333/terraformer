// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func edgeRoles(arnPrefix string, roles ...[2]string) string {
	body := "<Roles>"
	for _, r := range roles {
		body += `<member><RoleName>` + r[1] + `</RoleName><Path>` + r[0] + `</Path><Arn>` + arnPrefix + r[0] + r[1] + `</Arn><AssumeRolePolicyDocument>not-for-output</AssumeRolePolicyDocument></member>`
	}
	return body + "</Roles>"
}

func TestInventoryRolePolicies(t *testing.T) {
	const prefix = "arn:aws-us-gov:iam::123456789012:role"
	const more = `<IsTruncated>true</IsTruncated><Marker>next</Marker>`
	c := edgeScan(t, "aws_iam_role_policy", "us-gov-west-1", func(r *http.Request) (*http.Response, error) {
		action, marker := r.FormValue("Action"), r.FormValue("Marker")
		switch {
		case action == "ListRoles" && marker == "":
			return iamDiscoveryResponse(action, edgeRoles(prefix, [2]string{"/team/", "App"}, [2]string{"/", "Bare"})+more)
		case action == "ListRoles":
			return iamDiscoveryResponse(action, edgeRoles(prefix, [2]string{"/aws-reserved/sso.amazonaws.com/", "Admin"}))
		case action != "ListRolePolicies":
			t.Fatalf("read more than policy names: %s", action)
		case r.FormValue("RoleName") == "Bare":
			return iamDiscoveryResponse(action, `<PolicyNames/>`)
		case r.FormValue("RoleName") == "Admin":
			return iamDiscoveryResponse(action, `<PolicyNames><member>AwsSSOInlinePolicy</member></PolicyNames>`)
		case marker == "":
			return iamDiscoveryResponse(action, `<PolicyNames><member>read</member></PolicyNames>`+more)
		}
		return iamDiscoveryResponse(action, `<PolicyNames><member>write</member></PolicyNames>`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 3 {
		t.Fatal(c)
	}
	for i, want := range []inventory.Resource{
		{ID: "Admin:AwsSSOInlinePolicy", Name: "AwsSSOInlinePolicy", Ownership: "external"},
		{ID: "App:read", Name: "read", Ownership: "unknown"},
		{ID: "App:write", Name: "write", Ownership: "unknown"},
	} {
		r, role := c.Resources[i], []string{"Admin", "App", "App"}[i]
		if r.ID != want.ID || r.Name != want.Name || r.Ownership != want.Ownership || r.Config["role"] != role ||
			!slices.Equal(r.Links, []inventory.Link{{Relation: "role", Type: "aws_iam_role", ID: role, Region: "global"}}) {
			t.Error(r)
		}
	}
}

func TestInventoryRolePolicyCoverage(t *testing.T) {
	const prefix = "arn:aws:iam::123456789012:role"
	roles := edgeRoles(prefix, [2]string{"/", "First"}, [2]string{"/", "Second"})
	for _, tc := range []struct {
		name, roles, code, first string
		httpStatus               int
		status                   string
		resources                int
	}{
		{"no roles", `<Roles/>`, "", "", 0, inventory.Complete, 0},
		{"missing roles", ``, "", "", 0, inventory.Incomplete, 0},
		{"denied roles", "", "AccessDenied", "", 403, inventory.Denied, 0},
		{"denied role", roles, "AccessDenied", "", 403, inventory.Incomplete, 1},
		{"deleted role", roles, "NoSuchEntity", "", 404, inventory.Incomplete, 1},
		{"failed role", roles, "InvalidInput", "", 400, inventory.Incomplete, 0},
		{"missing names", roles, "", " ", 0, inventory.Incomplete, 0},
		{"invalid name", roles, "", `<PolicyNames><member>a:b</member></PolicyNames>`, 0, inventory.Incomplete, 1},
		{"foreign account", edgeRoles("arn:aws:iam::222222222222:role", [2]string{"/", "First"}), "", "", 0, inventory.Incomplete, 0},
		{"foreign partition", edgeRoles("arn:aws-cn:iam::123456789012:role", [2]string{"/", "First"}), "", "", 0, inventory.Incomplete, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := edgeScan(t, "aws_iam_role_policy", "us-east-1", func(r *http.Request) (*http.Response, error) {
				action, role := r.FormValue("Action"), r.FormValue("RoleName")
				switch {
				case tc.code != "" && (tc.roles == "" || role == "First"):
					return iamDiscoveryError(tc.httpStatus, tc.code)
				case action == "ListRoles":
					return iamDiscoveryResponse(action, tc.roles)
				case role == "First":
					return iamDiscoveryResponse(action, tc.first)
				}
				return iamDiscoveryResponse(action, `<PolicyNames><member>read</member></PolicyNames>`)
			})
			if c.Status != tc.status || len(c.Resources) != tc.resources || (c.Permission == "iam:ListRoles") != (tc.status == inventory.Denied) {
				t.Fatal(c)
			}
		})
	}
}
