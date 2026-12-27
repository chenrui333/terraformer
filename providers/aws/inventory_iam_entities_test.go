// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func iamEntities(entity, arnPrefix string, rows ...[2]string) string {
	body := "<" + entity + "s>"
	for _, r := range rows {
		body += "<member><" + entity + "Name>" + r[1] + "</" + entity + "Name><Path>" + r[0] + "</Path><Arn>" + arnPrefix + r[0] + r[1] + "</Arn></member>"
	}
	return body + "</" + entity + "s>"
}

func TestInventoryIAMUsersAndGroups(t *testing.T) {
	const more = `<IsTruncated>true</IsTruncated><Marker>next</Marker>`
	for entity, prefix := range map[string]string{"User": "arn:aws:iam::123456789012:user", "Group": "arn:aws:iam::123456789012:group"} {
		kind := map[string]string{"User": "user", "Group": "group"}[entity]
		t.Run(kind, func(t *testing.T) {
			checkFieldRows(t, "aws_iam_"+kind, []fieldRow{
				{"/", map[string]string{"path": "/"}},
				{"/ops/", map[string]string{"path": "/ops/"}},
			}, func(path string) inventory.Collection {
				return edgeScan(t, "aws_iam_"+kind, "us-east-1", func(r *http.Request) (*http.Response, error) {
					if r.FormValue("Marker") == "" {
						return iamDiscoveryResponse(r.FormValue("Action"), "<"+entity+"s/>"+more)
					}
					return iamDiscoveryResponse(r.FormValue("Action"), iamEntities(entity, prefix, [2]string{path, "Deploy"}))
				})
			})
			for _, tc := range []struct {
				name, body, status string
				resources          int
			}{
				{"empty", "<" + entity + "s/>", inventory.Complete, 0},
				{"missing list", "", inventory.Incomplete, 0},
				{"truncated without a marker", "<" + entity + "s/><IsTruncated>true</IsTruncated>", inventory.Incomplete, 0},
				{"foreign account", iamEntities(entity, "arn:aws:iam::222222222222:"+kind, [2]string{"/", "Other"}), inventory.Incomplete, 0},
				{"repeated name", iamEntities(entity, prefix, [2]string{"/", "Deploy"}, [2]string{"/", "Deploy"}), inventory.Incomplete, 1},
				{"denied", "denied", inventory.Denied, 0},
			} {
				c := edgeScan(t, "aws_iam_"+kind, "us-east-1", func(r *http.Request) (*http.Response, error) {
					if tc.body == "denied" {
						return iamDiscoveryError(403, "AccessDenied")
					}
					return iamDiscoveryResponse(r.FormValue("Action"), tc.body)
				})
				if c.Status != tc.status || len(c.Resources) != tc.resources || (c.Permission == "iam:List"+entity+"s") != (tc.status == inventory.Denied) {
					t.Errorf("%s: %+v", tc.name, c)
				}
			}

			// Inline policies: names only, and one denied entity hides no other.
			scan := func(denied string) inventory.Collection {
				return edgeScan(t, "aws_iam_"+kind+"_policy", "us-east-1", func(r *http.Request) (*http.Response, error) {
					switch action, name := r.FormValue("Action"), r.FormValue(entity+"Name"); {
					case action == "List"+entity+"s":
						return iamDiscoveryResponse(action, iamEntities(entity, prefix, [2]string{"/", "Bare"}, [2]string{"/", "Deploy"}))
					case action != "List"+entity+"Policies":
						t.Fatalf("read more than policy names: %s", action)
					case name == denied:
						return iamDiscoveryError(403, "AccessDenied")
					case name == "Bare":
						return iamDiscoveryResponse(action, "<PolicyNames/>")
					case r.FormValue("Marker") == "":
						return iamDiscoveryResponse(action, "<PolicyNames><member>read</member></PolicyNames>"+more)
					}
					return iamDiscoveryResponse(r.FormValue("Action"), "<PolicyNames><member>write</member></PolicyNames>")
				})
			}
			c := scan("")
			link := inventory.Link{Relation: kind, Type: "aws_iam_" + kind, ID: "Deploy", Region: "global"}
			if c.Status != inventory.Complete || len(c.Resources) != 2 || c.Resources[0].ID != "Deploy:read" || c.Resources[1].ID != "Deploy:write" ||
				c.Resources[0].Ownership != "unknown" || c.Resources[0].Config[kind] != "Deploy" || !slices.Equal(c.Resources[0].Links, []inventory.Link{link}) {
				t.Error(c)
			}
			if c := scan("Bare"); c.Status != inventory.Incomplete || len(c.Resources) != 2 {
				t.Error(c)
			}
		})
	}
}
