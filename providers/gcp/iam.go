// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	admin "cloud.google.com/go/iam/admin/apiv1"
	"cloud.google.com/go/iam/admin/apiv1/adminpb"
	"google.golang.org/api/cloudresourcemanager/v1"
	"google.golang.org/api/iterator"

	"github.com/chenrui333/terraformer/terraformutils"
)

const (
	iamAccount = "service_account"
	iamRole    = "project_iam_custom_role"
	iamMember  = "project_iam_member"
)

var accountEmail = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]@`)

var IamAllowEmptyValues = []string{"tags."}

var IamAdditionalFields = map[string]interface{}{}

type IamGenerator struct {
	GCPService
}

type serviceAccountIterator interface {
	Next() (*adminpb.ServiceAccount, error)
}

func (g *IamGenerator) appendAccount(resources []terraformutils.Resource, account *adminpb.ServiceAccount) []terraformutils.Resource {
	if !accountEmail.MatchString(account.Email) {
		return resources
	}
	return append(resources, terraformutils.NewSimpleResource(account.Name, account.UniqueId, "google_"+iamAccount, g.ProviderName, IamAllowEmptyValues))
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
		resources = g.appendAccount(resources, account)
	}
}

func (g *IamGenerator) loadIAMAdmin(ctx context.Context, client *admin.IamClient, project string, accounts, roles bool) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	parent := "projects/" + project
	if accounts {
		prefix := parent + "/serviceAccounts/"
		if emails := g.exactNames(iamAccount, prefix, "email"); emails != nil {
			for _, email := range emails {
				account, err := client.GetServiceAccount(ctx, &adminpb.GetServiceAccountRequest{Name: prefix + email})
				if err != nil {
					return nil, fmt.Errorf("get iam service account: %w", err)
				}
				if account.Name != prefix+email {
					return nil, errors.New("iam: unexpected service account identity")
				}
				resources = g.appendAccount(resources, account)
			}
		} else {
			listed, err := g.createServiceAccountResources(client.ListServiceAccounts(ctx, &adminpb.ListServiceAccountsRequest{Name: parent}))
			if err != nil {
				return nil, err
			}
			resources = listed
		}
	}
	if roles {
		prefix := parent + "/roles/"
		visit := func(role *adminpb.Role) error {
			if role.Deleted {
				return nil
			}
			id, ok := strings.CutPrefix(role.Name, prefix)
			if !ok || !resourceSegment(id) {
				return errors.New("iam: invalid project role identity")
			}
			resources = append(resources, terraformutils.NewResource(role.Name, role.Name, "google_"+iamRole, g.ProviderName,
				map[string]string{"project": project, "role_id": id}, IamAllowEmptyValues, IamAdditionalFields))
			return nil
		}
		if ids := g.exactNames(iamRole, prefix, "role_id"); ids != nil {
			for _, id := range ids {
				role, err := client.GetRole(ctx, &adminpb.GetRoleRequest{Name: prefix + id})
				if err != nil {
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
			it := client.ListRolesIter(ctx, &adminpb.ListRolesRequest{Parent: parent})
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
			if err := grants.add(binding.Role, member, condition); err != nil {
				return nil, err
			}
		}
	}
	return grants.resources, nil
}

func (g *IamGenerator) InitResources() error {
	ctx := context.Background()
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
		cm, err := cloudresourcemanager.NewService(ctx)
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
