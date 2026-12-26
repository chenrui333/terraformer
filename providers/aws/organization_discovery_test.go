// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const organizationDenied = `{"__type":"AccessDeniedException","message":"You don't have permissions to access this resource."}`

// discoverOrganization serves a management account. Answers replace the
// defaults; an operation without either returns an empty list.
func discoverOrganization(t *testing.T, filter string, answers map[string]string) (*OrganizationGenerator, error) {
	t.Helper()
	g := &OrganizationGenerator{AWSService: discoveryAnswers(func(operation, request string) (int, string) {
		if operation == "ListAccountsForParent" && !strings.Contains(request, `"r-root"`) {
			operation = "nested accounts"
		} else if operation == "ListOrganizationalUnitsForParent" && !strings.Contains(request, `"r-root"`) {
			operation = "nested units"
		}
		answer, ok := answers[operation]
		if !ok {
			answer = map[string]string{
				"DescribeOrganization": `{"Organization":{"Id":"o-example","MasterAccountId":"111111111111"}}`,
				"ListRoots":            `{"Roots":[{"Id":"r-root"}]}`,
			}[operation]
		}
		if answer == organizationDenied {
			return 400, answer
		}
		return 200, answer
	})}
	if filter != "" {
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
	}
	err := g.InitResources()
	if err == nil {
		g.InitialCleanup()
		g.PostRefreshCleanup()
	}
	return g, err
}

// organizationAddresses maps the addresses of a type to import IDs.
func organizationAddresses(g *OrganizationGenerator, kind string) map[string]string {
	addresses := map[string]string{}
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == kind {
			addresses[r.ResourceName] = r.InstanceState.ID
		}
	}
	return addresses
}

func TestOrganizationIsImportedOnce(t *testing.T) {
	accounts := map[string]string{
		"ListAccountsForParent":            `{"Accounts":[{"Id":"111111111111","Name":"management","State":"ACTIVE"},{"Id":"222222222222","Name":"dev"}]}`,
		"ListOrganizationalUnitsForParent": `{"OrganizationalUnits":[{"Id":"ou-1","Name":"workloads"}]}`,
		"nested accounts":                  `{"Accounts":[{"Id":"333333333333","Name":"prod"}]}`,
	}
	g, err := discoverOrganization(t, "", accounts)
	if err != nil {
		t.Fatal(err)
	}
	if got := awsResourceIDs(g.Resources, "aws_organizations_organization"); !slices.Equal(got, []string{"o-example"}) {
		t.Errorf("organizations = %q, want only o-example", got)
	}
	got := organizationAddresses(g, "aws_organizations_account")
	if len(got) != 3 || got["tfer--management"] != "111111111111" || got["tfer--dev"] != "222222222222" || got["tfer--prod"] != "333333333333" {
		t.Errorf("account addresses changed: %v", got)
	}

	// Earlier releases used account IDs. A saved filter must not find nothing.
	_, err = discoverOrganization(t, "organizations_organization=222222222222", accounts)
	if err == nil {
		t.Fatal("filter by account ID: want an error")
	}
	// The import command prints discovery errors in this form.
	if shown := importreport.ProviderFailure("resource discovery", err).Error(); !strings.Contains(shown, "222222222222") || !strings.Contains(shown, "o-example") {
		t.Errorf("filter by account ID: users see %q, want both IDs", shown)
	}
	g, err = discoverOrganization(t, "organizations_organization=o-example", accounts)
	if got := awsResourceIDs(g.Resources, "aws_organizations_organization"); err != nil || !slices.Equal(got, []string{"o-example"}) {
		t.Errorf("filter by organization ID = %q, %v", got, err)
	}
}

// Organizations may return an empty page before the last one.
func TestOrganizationRootsAfterEmptyPage(t *testing.T) {
	g := &OrganizationGenerator{AWSService: discoveryAnswers(func(operation, request string) (int, string) {
		switch operation {
		case "DescribeOrganization":
			return 200, `{"Organization":{"Id":"o-example"}}`
		case "ListRoots":
			if !strings.Contains(request, "page-2") {
				return 200, `{"Roots":[],"NextToken":"page-2"}`
			}
			return 200, `{"Roots":[{"Id":"r-root"}]}`
		case "ListAccountsForParent":
			return 200, `{"Accounts":[{"Id":"111111111111","Name":"dev"}]}`
		}
		return 200, ""
	})}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	assertResourceIDs(t, g.Resources, "aws_organizations_organization o-example", "aws_organizations_account 111111111111")
}

// The provider cannot read a closed account, and tells users to remove an
// AWS-managed policy from state.
func TestOrganizationSkipsClosedAccountsAndManagedPolicies(t *testing.T) {
	answers := map[string]string{
		"ListAccountsForParent": `{"Accounts":[{"Id":"111111111111","Name":"dev","State":"ACTIVE"},{"Id":"222222222222","Name":"suspended","State":"SUSPENDED"},{"Id":"333333333333","Name":"old","State":"CLOSED"}]}`,
		"ListPolicies":          `{"Policies":[{"Id":"p-FullAWSAccess","Name":"FullAWSAccess","AwsManaged":true},{"Id":"p-custom","Name":"deny","AwsManaged":false}]}`,
		"ListTargetsForPolicy":  `{"Targets":[{"TargetId":"r-root"}]}`,
	}
	for _, tc := range []struct{ kind, id string }{{"organizations_account", "333333333333"}, {"organizations_policy", "p-FullAWSAccess"}} {
		checkDiscoverySkip(t, tc.kind, tc.id, func(t *testing.T, filter string) error {
			g, err := discoverOrganization(t, "", answers)
			if err != nil {
				return err
			}
			// The attachment is the user's own, whoever owns the policy.
			assertResourceIDs(t, g.Resources, "aws_organizations_organization o-example", "aws_organizations_account 111111111111",
				"aws_organizations_account 222222222222", "aws_organizations_policy_attachment r-root:p-FullAWSAccess",
				"aws_organizations_policy p-custom", "aws_organizations_policy_attachment r-root:p-custom")
			_, err = discoverOrganization(t, filter, answers)
			return err
		})
	}
}

// A member account can describe the organization, but cannot list its roots.
func TestOrganizationInMemberAccount(t *testing.T) {
	g, err := discoverOrganization(t, "", map[string]string{"ListRoots": organizationDenied})
	if err == nil || !strings.Contains(err.Error(), "management account") {
		t.Errorf("error = %v, want one that names the management account", err)
	}
	if len(g.Resources) != 0 {
		t.Errorf("member account claimed %v", g.Resources)
	}
	if _, err := discoverOrganization(t, "", map[string]string{"DescribeOrganization": organizationDenied}); err == nil {
		t.Error("a denied DescribeOrganization call was ignored")
	}
}
