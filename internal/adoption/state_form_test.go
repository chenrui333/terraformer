// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const (
	urlType       = "aws_lambda_function_url"
	providersType = "aws_ecs_cluster_capacity_providers"
	webFunction   = "arn:aws:lambda:us-east-1:" + testAccount + ":function:web"
	devCluster    = "arn:aws:ecs:us-east-1:" + testAccount + ":cluster/dev"
)

// The provider keeps an ARN that it was given in the state ID. The ARN and the
// name are the same object, so together they are duplicate owners.
func TestARNStateForms(t *testing.T) {
	for _, tc := range []struct{ kind, key, attrs, plain string }{
		{urlType, "web", `"id":"` + webFunction + `","function_name":"` + webFunction + `","qualifier":"","function_arn":"` + webFunction + `"`, `"id":"web"`},
		{urlType, "web/live", `"id":"` + webFunction + `/live","function_name":"` + webFunction + `","qualifier":"live","function_arn":"` + webFunction + `:live"`, `"id":"web/live"`},
		{urlType, "web/live", `"id":"` + webFunction + `/live"`, `"id":"web/live","function_name":"web","qualifier":"live","function_arn":"` + webFunction + `"`},
		{providersType, "dev", `"id":"` + devCluster + `","cluster_name":"dev"`, `"id":"dev","cluster_name":"dev"`},
	} {
		t.Run(tc.kind+"/"+tc.key, func(t *testing.T) {
			long, short := tc.kind+` "attributes":{`+tc.attrs+`}`, tc.kind+` "attributes":{`+tc.plain+`}`
			for want, instances := range map[string][]string{"managed": {long}, "duplicate_owners": {long, short}} {
				r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", identityRows(tc.kind, tc.key)), []string{identityState(t, "", instances...)}, []string{"1:aws:" + testAccount + ":us-east-1"}, nil, "")
				if err != nil || r.Unsupported != 0 || len(r.Findings) != 1 || r.Findings[0].Status != want {
					t.Errorf("want %s, got %+v, %v", want, r, err)
				}
			}
		})
	}
}

// A form that could name more than one object stays unsupported. Fields that
// name different objects stop the review.
func TestARNStateFormLimits(t *testing.T) {
	for _, tc := range []struct{ name, kind, attrs, want string }{
		// The provider sends both qualifiers and Lambda decides.
		{"qualified ARN", urlType, `"id":"` + webFunction + `:live"`, "unsupported"},
		{"two qualifiers", urlType, `"id":"` + webFunction + `:live/next"`, "unsupported"},
		{"partial ARN", urlType, `"id":"` + testAccount + `:function:web"`, "unsupported"},
		{"not a cluster", providersType, `"id":"arn:aws:ecs:us-east-1:` + testAccount + `:service/dev"`, "unsupported"},
		{"another function", urlType, `"id":"` + webFunction + `","function_arn":"` + webFunction + `-2"`, ""},
		{"another alias", urlType, `"id":"web/live","function_arn":"` + webFunction + `:next"`, ""},
		{"another qualifier", urlType, `"id":"` + webFunction + `/live","qualifier":"next"`, ""},
		{"another cluster", providersType, `"id":"` + devCluster + `","cluster_name":"prod"`, ""},
		{"another account", providersType, `"id":"arn:aws:ecs:us-east-1:210987654321:cluster/dev"`, ""},
		{"another region", urlType, `"id":"arn:aws:lambda:us-west-2:` + testAccount + `:function:web"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := identityState(t, "", tc.kind+` "attributes":{`+tc.attrs+`}`)
			key := map[string]string{urlType: "web", providersType: "dev"}[tc.kind]
			r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", identityRows(tc.kind, key)), []string{state}, []string{"1:aws:" + testAccount + ":us-east-1"}, nil, "")
			if tc.want == "" {
				if err == nil {
					t.Fatalf("accepted conflicting fields: %+v", r)
				}
				return
			}
			if err != nil || r.Unsupported != 1 || len(r.Findings) != 1 || r.Findings[0].Status != tc.want || len(r.Findings[0].Owners) != 0 {
				t.Fatalf("want %s, got %+v, %v", tc.want, r, err)
			}
		})
	}
}

func TestDefaultDHCPOptionsOwner(t *testing.T) {
	const kind, id = "aws_vpc_dhcp_options", "dopt-0123456789abcdef0"
	attrs := `"attributes":{"id":"` + id + `","owner_id":"` + testAccount + `","arn":"arn:aws:ec2:us-east-1:` + testAccount + `:dhcp-options/` + id + `"}`
	row := identityRows(kind, id)
	row.Resources[0].Ownership, row.Resources[0].Evidence = "external", []string{"provider-managed"}
	for _, instances := range [][]string{
		{"aws_default_vpc_dhcp_options " + attrs},
		{"aws_default_vpc_dhcp_options " + attrs, kind + " " + attrs},
	} {
		r, err := CompareSnapshot(identitySnapshot(t, "us-east-1", inventory.Collection{Type: kind, Status: inventory.Complete, Resources: row.Resources}),
			[]string{identityState(t, "", instances...)}, []string{"1:aws:" + testAccount + ":us-east-1"}, nil, "")
		if err != nil || r.Unsupported != 0 || len(r.Findings) != 1 || len(r.Findings[0].Owners) != len(instances) || r.Findings[0].Block != "" {
			t.Errorf("want %d owners, got %+v, %v", len(instances), r, err)
		}
	}
}
