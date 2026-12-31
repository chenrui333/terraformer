// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	admin "cloud.google.com/go/iam/admin/apiv1"
	"cloud.google.com/go/iam/admin/apiv1/adminpb"
	"github.com/googleapis/gax-go/v2"
	"google.golang.org/api/cloudresourcemanager/v1"
	"google.golang.org/api/iterator"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

const (
	iamAccount = "service_account"
	iamRole    = "project_iam_custom_role"
	iamMember  = "project_iam_member"
)

// google_service_account can only create accounts in this domain. Google
// creates the App Engine and Compute Engine defaults under other domains.
var accountEmail = lazyregexp.New(`^[a-z][a-z0-9-]{4,28}[a-z0-9]@[a-z0-9.-]+\.iam\.gserviceaccount\.com$`)

// Service agents belong to Google. Their numeric account names are reserved.
var (
	serviceAgent     = lazyregexp.New(`^serviceAccount:service-[0-9]+@[a-z0-9.-]+\.iam\.gserviceaccount\.com$`)
	apisServiceAgent = lazyregexp.New(`^serviceAccount:[0-9]+@cloudservices\.gserviceaccount\.com$`)
	cloudBuildAgent  = lazyregexp.New(`^serviceAccount:[0-9]+@cloudbuild\.gserviceaccount\.com$`)
)

// managedGrant matches only the role that Google itself grants to an agent.
// Any other role, such as access to a KMS key, was granted by the user. So was
// a custom role (projects/... or organizations/...), whatever its name.
func managedGrant(role, member string) bool {
	if !strings.HasPrefix(role, "roles/") {
		return false
	}
	switch {
	case serviceAgent.MatchString(member):
		return strings.HasSuffix(strings.ToLower(role), "serviceagent") || role == "roles/firebaserules.system"
	case apisServiceAgent.MatchString(member):
		return role == "roles/editor"
	case cloudBuildAgent.MatchString(member):
		return role == "roles/cloudbuild.builds.builder"
	}
	return false
}

var IamAllowEmptyValues = []string{"tags."}

var IamAdditionalFields = map[string]interface{}{}

type IamGenerator struct {
	GCPService
}

type serviceAccountIterator interface {
	Next() (*adminpb.ServiceAccount, error)
}

func (g *IamGenerator) appendAccount(resources []terraformutils.Resource, account *adminpb.ServiceAccount) ([]terraformutils.Resource, error) {
	if !g.selected(iamAccount, account.Name, "email", account.Email) {
		return resources, nil
	}
	if !accountEmail.MatchString(account.Email) {
		return resources, g.ineligible(importreport.ReasonProviderManaged, iamAccount, account.Email, "not a user-created service account", g.typed(iamAccount, "id", "email"))
	}
	return append(resources, terraformutils.NewSimpleResource(account.Name, account.UniqueId, "google_"+iamAccount, g.ProviderName, IamAllowEmptyValues)), nil
}

func (g *IamGenerator) createServiceAccountResources(accounts serviceAccountIterator) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	for {
		account, err := accounts.Next()
		if errors.Is(err, iterator.Done) {
			return resources, nil
		}
		if err != nil {
			return nil, fmt.Errorf("list iam service accounts: %w", err)
		}
		if resources, err = g.appendAccount(resources, account); err != nil {
			return nil, err
		}
	}
}

func (g *IamGenerator) loadIAMAdmin(ctx context.Context, client *admin.IamClient, project string, accounts, roles bool) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	options := []gax.CallOption{grpcRetry(ctx), gax.WithTimeout(callTimeout)}
	parent := "projects/" + project
	if accounts {
		prefix := parent + "/serviceAccounts/"
		if emails := g.exactNames(iamAccount, prefix, "email"); emails != nil {
			for _, email := range emails {
				account, err := client.GetServiceAccount(ctx, &adminpb.GetServiceAccountRequest{Name: prefix + email}, options...)
				if err != nil {
					if g.absent(iamAccount, prefix, email, err) {
						continue
					}
					return nil, fmt.Errorf("get iam service account: %w", err)
				}
				if account.Name != prefix+email {
					return nil, errors.New("iam: unexpected service account identity")
				}
				if resources, err = g.appendAccount(resources, account); err != nil {
					return nil, err
				}
			}
		} else {
			listed, err := g.createServiceAccountResources(client.ListServiceAccounts(ctx, &adminpb.ListServiceAccountsRequest{Name: parent}, options...))
			if err != nil {
				return nil, err
			}
			resources = listed
		}
	}
	if roles {
		prefix := parent + "/roles/"
		visit := func(role *adminpb.Role) error {
			id, ok := strings.CutPrefix(role.Name, prefix)
			if !ok || !resourceSegment(id) {
				return errors.New("iam: invalid project role identity")
			}
			if !g.selected(iamRole, role.Name, "role_id", id) {
				return nil
			}
			if role.Deleted {
				return g.ineligible(importreport.ReasonDeleted, iamRole, id, "the role is deleted", g.typed(iamRole, "id", "role_id"))
			}
			resources = append(resources, terraformutils.NewResource(role.Name, role.Name, "google_"+iamRole, g.ProviderName,
				map[string]string{"project": project, "role_id": id}, IamAllowEmptyValues, IamAdditionalFields))
			return nil
		}
		if ids := g.exactNames(iamRole, prefix, "role_id"); ids != nil {
			for _, id := range ids {
				role, err := client.GetRole(ctx, &adminpb.GetRoleRequest{Name: prefix + id}, options...)
				if err != nil {
					if g.absent(iamRole, prefix, id, err) {
						continue
					}
					return nil, fmt.Errorf("get iam custom role: %w", err)
				}
				if role.Name != prefix+id {
					return nil, errors.New("iam: unexpected project role identity")
				}
				if err := visit(role); err != nil {
					return nil, err
				}
			}
		} else {
			it := client.ListRolesIter(ctx, &adminpb.ListRolesRequest{Parent: parent}, options...)
			for {
				role, err := it.Next()
				if errors.Is(err, iterator.Done) {
					break
				}
				if err != nil {
					return nil, fmt.Errorf("list iam custom roles: %w", err)
				}
				if err := visit(role); err != nil {
					return nil, err
				}
			}
		}
	}
	return resources, nil
}

func (g *IamGenerator) createIamMemberResources(policy *cloudresourcemanager.Policy, project string) ([]terraformutils.Resource, error) {
	grants := newIAMGrants(project, "project", "google_"+iamMember, g.ProviderName)
	roles, members := g.values(iamMember, "role"), g.values(iamMember, "member")
	for _, binding := range policy.Bindings {
		if !matchesValue(roles, binding.Role) {
			continue
		}
		var condition iamCondition
		if c := binding.Condition; c != nil {
			condition = iamCondition{present: true, title: c.Title, description: c.Description, expression: c.Expression}
		}
		for _, member := range binding.Members {
			if !matchesValue(members, member) {
				continue
			}
			if managedGrant(binding.Role, member) && !g.typed(iamMember, "id", "member") {
				log.Printf("Skipping google_%s %s for %s: granted by Google; select the member to import it", iamMember, binding.Role, member)
				g.CountObjects(importreport.ReasonProviderManaged, "google_"+iamMember, 1)
				continue
			}
			if err := grants.add(binding.Role, member, condition); err != nil {
				return nil, err
			}
		}
	}
	return grants.resources, nil
}

func (g *IamGenerator) InitResources() error {
	ctx := g.context()
	project := g.GetArgs()["project"].(string)
	accounts := g.selects(iamAccount, iamRole, iamMember)
	roles := g.selects(iamRole, iamAccount, iamMember)
	var resources []terraformutils.Resource
	if accounts || roles {
		client, err := admin.NewIamClient(ctx)
		if err != nil {
			return err
		}
		defer client.Close()
		adminResources, err := g.loadIAMAdmin(ctx, client, project, accounts, roles)
		if err != nil {
			return err
		}
		resources = adminResources
	}
	if g.selects(iamMember, iamAccount, iamRole) {
		options, err := restRetries(ctx, cloudresourcemanagerAPI)
		if err != nil {
			return err
		}
		cm, err := cloudresourcemanager.NewService(ctx, options...)
		if err != nil {
			return err
		}
		policy, err := cm.Projects.GetIamPolicy(project, &cloudresourcemanager.GetIamPolicyRequest{
			Options: &cloudresourcemanager.GetPolicyOptions{RequestedPolicyVersion: 3},
		}).Context(ctx).Do()
		if err != nil {
			return fmt.Errorf("get project IAM policy: %w", err)
		}
		members, err := g.createIamMemberResources(policy, project)
		if err != nil {
			return err
		}
		resources = append(resources, members...)
	}
	g.Resources = resources
	return nil
}

func (g *IamGenerator) PostConvertHook() error {
	return escapeIAMMembers(g.Resources, "google_"+iamMember)
}
