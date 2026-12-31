// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/api/iamuum/iamuumv2"
	"github.com/IBM-Cloud/bluemix-go/api/usermanagement/usermanagementv2"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/iamidentityv1"
	"github.com/IBM/platform-services-go-sdk/iampolicymanagementv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

type IAMGenerator struct {
	IBMService
}

func (g IAMGenerator) loadUserPolicies(policyID string, user string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		fmt.Sprintf("%s/%s", user, policyID),
		normalizeResourceName("iam_user_policy", false),
		"ibm_iam_user_policy",
		"ibm",
		[]string{})
	return resources
}

func (g IAMGenerator) loadAccessGroups(grpID, grpName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		grpID,
		normalizeResourceName(grpName, false),
		"ibm_iam_access_group",
		"ibm",
		[]string{})
	return resources
}

func (g IAMGenerator) loadServiceIDs(grpID, grpName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		grpID,
		normalizeResourceName(grpName, false),
		"ibm_iam_service_id",
		"ibm",
		[]string{})
	return resources
}

func (g IAMGenerator) loadAuthPolicies(policyID string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		policyID,
		normalizeResourceName("iam_authorization_policy", false),
		"ibm_iam_authorization_policy",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{})

	// Conflict parameters
	resource.IgnoreKeys = append(resource.IgnoreKeys,
		"^subject_attributes$",
		"^resource_attributes$",
		"^source_resource_instance_id$",
		"^target_resource_instance_id$",
		"^transaction_id$",
	)
	return resource
}

func (g IAMGenerator) loadCustomRoles(roleID, roleName string) terraformutils.Resource {
	resources := terraformutils.NewSimpleResource(
		roleID,
		normalizeResourceName(roleName, false),
		"ibm_iam_custom_role",
		"ibm",
		[]string{})
	return resources
}

func (g IAMGenerator) loadServicePolicies(serviceID, policyID string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", serviceID, policyID),
		normalizeResourceName("iam_service_policy", false),
		"ibm_iam_service_policy",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

func (g IAMGenerator) loadAccessGroupMembers(grpID string, dependsOn []string, grpName string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", grpID, grpID),
		normalizeResourceName(grpName, false),
		"ibm_iam_access_group_members",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

func (g IAMGenerator) loadAccessGroupPolicies(grpID, policyID string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", grpID, policyID),
		normalizeResourceName("iam_access_group_policy", false),
		"ibm_iam_access_group_policy",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

func (g IAMGenerator) loadAccessGroupDynamicPolicies(grpID, ruleID, name string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", grpID, ruleID),
		normalizeResourceName(name, false),
		"ibm_iam_access_group_dynamic_rule",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

func (g *IAMGenerator) InitResources() error {
	bmxConfig := &bluemix.Config{
		BluemixAPIKey: os.Getenv("IC_API_KEY"),
	}
	sess, err := session.New(bmxConfig)
	if err != nil {
		return err
	}

	err = authenticateAPIKey(sess)
	if err != nil {
		return err
	}
	generation := envFallBack([]string{"Generation"}, "2")
	gen, err := strconv.Atoi(generation)
	if err != nil {
		return err
	}
	userInfo, err := fetchUserDetails(sess, gen)
	if err != nil {
		return err
	}
	accountID := userInfo.userAccount

	if err := g.addUserPolicies(sess, accountID); err != nil {
		return err
	}
	if err := g.addAccessGroups(sess, accountID); err != nil {
		return err
	}
	if err := g.addServiceIDsAndAccountPolicies(accountID); err != nil {
		return err
	}
	return g.finishInventory()
}

func (g *IAMGenerator) addUserPolicies(sess *session.Session, accountID string) error {
	users, err := listUsers(sess, accountID)
	if err != nil {
		return fmt.Errorf("error retrieving users: %w", err)
	}
	policyClient, err := sessionPolicyClient(sess)
	if err != nil {
		return err
	}

	for i := range users {
		// User policies
		policies, err := listPolicies(policyClient, iampolicymanagementv1.ListPoliciesOptions{
			AccountID: &accountID,
			IamID:     &users[i].IamID,
			Type:      core.StringPtr("access"),
		})
		if err != nil {
			return fmt.Errorf("error retrieving user policy: %w", err)
		}
		for _, p := range policies {
			g.Resources = append(g.Resources, g.loadUserPolicies(*p.ID, users[i].Email))
		}
	}
	return nil
}

// listUsers sends the requests of usermanagementv2's ListUsers, which cannot
// tell a missing directory from a missing later page. An account without a
// directory has no users.
func listUsers(sess *session.Session, accountID string) ([]usermanagementv2.UserInfo, error) {
	directory, err := inventoryClient(sess, bluemix.UserManagement, sess.Config.EndpointLocator.UserManagementEndpoint)
	if err != nil {
		return nil, err
	}
	return cursorPages(func(next *string) (page[usermanagementv2.UserInfo], error) {
		path := "/v2/accounts/" + accountID + "/users"
		if next != nil {
			path += "?_start=" + url.QueryEscape(*next)
		}
		var list struct {
			NextURL   *string                     `json:"next_url"`
			Resources []usermanagementv2.UserInfo `json:"resources"`
			Total     *int64                      `json:"total_results"`
		}
		response, err := directory.Get(path, &list) //nolint:bodyclose // The client reads and closes the body.
		var p page[usermanagementv2.UserInfo]
		if next == nil && response != nil && response.StatusCode == http.StatusNotFound {
			return p, nil
		}
		if err != nil {
			return p, err
		}
		p.items, p.total = list.Resources, list.Total
		if list.NextURL != nil {
			p.next, err = linkToken(list.NextURL, "_start")
		}
		return p, err
	}, func(user *usermanagementv2.UserInfo) *string { return &user.IamID })
}

// sessionPolicyClient uses the endpoints configured for the session's own clients.
func sessionPolicyClient(sess *session.Session) (*iampolicymanagementv1.IamPolicyManagementV1, error) {
	// IAMPAPEndpoint reads a variable that the provider plugin does not know.
	policyURL, err := sess.Config.EndpointLocator.IAMEndpoint()
	if err != nil {
		return nil, err
	}
	client, err := iampolicymanagementv1.NewIamPolicyManagementV1(&iampolicymanagementv1.IamPolicyManagementV1Options{
		URL: policyURL,
		Authenticator: &core.IamAuthenticator{
			ApiKey: sess.Config.BluemixAPIKey,
			URL:    policyURL,
		},
	})
	if err != nil {
		return nil, err
	}
	client.EnableRetries(readRetries, longestRetryWait)
	return client, nil
}

// listPolicies reads every page; IAM returns 50 policies at a time by default.
func listPolicies(client *iampolicymanagementv1.IamPolicyManagementV1, options iampolicymanagementv1.ListPoliciesOptions) ([]iampolicymanagementv1.PolicyTemplateMetaData, error) {
	return cursorPages(func(start *string) (page[iampolicymanagementv1.PolicyTemplateMetaData], error) {
		options.Start = start
		list, _, err := client.ListPolicies(&options)
		if err != nil || list == nil {
			return page[iampolicymanagementv1.PolicyTemplateMetaData]{}, pageError(err)
		}
		p := page[iampolicymanagementv1.PolicyTemplateMetaData]{items: list.Policies}
		if list.Next != nil {
			p.next, err = startToken(list.Next.Start, list.Next.Href)
		}
		return p, err
	}, func(item *iampolicymanagementv1.PolicyTemplateMetaData) *string { return item.ID })
}

func (g *IAMGenerator) addAccessGroups(sess *session.Session, accountID string) error {
	policyClient, err := sessionPolicyClient(sess)
	if err != nil {
		return err
	}
	iamuumClient, err := iamuumv2.New(sess)
	if err != nil {
		return err
	}

	agrps, err := listAccessGroups(sess, accountID)
	if err != nil {
		return err
	}
	for _, group := range agrps {
		g.Resources = append(g.Resources, g.loadAccessGroups(group.ID, group.Name))
		var dependsOn []string
		dependsOn = append(dependsOn,
			parentID("ibm_iam_access_group", group.ID))
		g.Resources = append(g.Resources, g.loadAccessGroupMembers(group.ID, dependsOn, group.Name))

		policies, err := listPolicies(policyClient, iampolicymanagementv1.ListPoliciesOptions{
			AccountID:     &accountID,
			AccessGroupID: &group.ID,
			Type:          core.StringPtr("access"),
		})
		if err != nil {
			return fmt.Errorf("error retrieving access group policy: %w", err)
		}
		for _, p := range policies {
			g.Resources = append(g.Resources, g.loadAccessGroupPolicies(group.ID, *p.ID, dependsOn))
		}

		dynamicPolicies, err := iamuumClient.DynamicRule().List(group.ID)
		if err != nil {
			return err
		}
		for _, d := range dynamicPolicies {
			g.Resources = append(g.Resources, g.loadAccessGroupDynamicPolicies(group.ID, d.RuleID, d.Name, dependsOn))
		}
	}
	return nil
}

func (g *IAMGenerator) addServiceIDsAndAccountPolicies(accountID string) error {
	// service id and service policy
	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return fmt.Errorf("no API key set")
	}

	iamIDurl := "https://iam.cloud.ibm.com"
	iamOptions := &iamidentityv1.IamIdentityV1Options{
		URL: envFallBack([]string{"IBMCLOUD_IAM_API_ENDPOINT"}, iamIDurl),
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
			URL:    GetAuthEndPoint(),
		},
	}

	iamPolicyOptions := &iampolicymanagementv1.IamPolicyManagementV1Options{
		URL: envFallBack([]string{"IBMCLOUD_IAM_API_ENDPOINT"}, iamIDurl),
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
			URL:    GetAuthEndPoint(),
		},
	}

	iamIDClient, err := iamidentityv1.NewIamIdentityV1(iamOptions)
	if err != nil {
		return err
	}
	iamIDClient.EnableRetries(readRetries, longestRetryWait)

	iamPolicyClient, err := iampolicymanagementv1.NewIamPolicyManagementV1(iamPolicyOptions)
	if err != nil {
		return err
	}
	iamPolicyClient.EnableRetries(readRetries, longestRetryWait)

	serviceIDs, err := listServiceIDs(iamIDClient, accountID)
	if err != nil {
		return err
	}
	if err := g.addServicePolicies(iamPolicyClient, accountID, serviceIDs); err != nil {
		return err
	}
	if err := g.addAuthPolicies(iamPolicyClient, accountID); err != nil {
		return err
	}
	return g.addCustomRoles(iamPolicyClient, accountID)
}

func listServiceIDs(identity *iamidentityv1.IamIdentityV1, accountID string) ([]iamidentityv1.ServiceID, error) {
	var pageSize int64 = 100
	return cursorPages(func(token *string) (page[iamidentityv1.ServiceID], error) {
		list, _, err := identity.ListServiceIds(&iamidentityv1.ListServiceIdsOptions{
			AccountID: &accountID, Pagesize: &pageSize, Pagetoken: token,
		})
		if err != nil || list == nil {
			return page[iamidentityv1.ServiceID]{}, fmt.Errorf("listing service IDs: %w", pageError(err))
		}
		p := page[iamidentityv1.ServiceID]{items: list.Serviceids}
		if list.Next != nil {
			p.next, err = linkToken(list.Next, "pagetoken")
		}
		return p, err
	}, func(service *iamidentityv1.ServiceID) *string { return service.ID })
}

func (g *IAMGenerator) addServicePolicies(iamPolicyClient *iampolicymanagementv1.IamPolicyManagementV1, accountID string, services []iamidentityv1.ServiceID) error {
	// loop through all service IDs and fetch policies correspponds to each service ID
	for _, service := range services {
		g.Resources = append(g.Resources, g.loadServiceIDs(*service.ID, *service.Name))
		var dependsOn []string
		dependsOn = append(dependsOn,
			parentID("ibm_iam_service_id", *service.ID))

		policies, err := listPolicies(iamPolicyClient, iampolicymanagementv1.ListPoliciesOptions{
			AccountID: &accountID,
			IamID:     service.IamID,
			Type:      core.StringPtr("access"),
		})
		if err != nil {
			return fmt.Errorf("error retrieving service policy: %w", err)
		}

		for _, p := range policies {
			g.Resources = append(g.Resources, g.loadServicePolicies(*service.ID, *p.ID, dependsOn))
		}
	}

	return nil
}

func (g *IAMGenerator) addAuthPolicies(iamPolicyClient *iampolicymanagementv1.IamPolicyManagementV1, accountID string) error {
	authPolicies, err := listPolicies(iamPolicyClient, iampolicymanagementv1.ListPoliciesOptions{
		AccountID: &accountID,
		Type:      core.StringPtr("authorization"),
	})
	if err != nil {
		return fmt.Errorf("error retrieving authorization policy: %w", err)
	}

	for _, ap := range authPolicies {
		g.Resources = append(g.Resources, g.loadAuthPolicies(*ap.ID))
	}

	return nil
}

func (g *IAMGenerator) addCustomRoles(iamPolicyClient *iampolicymanagementv1.IamPolicyManagementV1, accountID string) error {
	listCustomRoleOptions := iampolicymanagementv1.ListRolesOptions{
		AccountID: core.StringPtr(accountID),
	}

	rolesList, _, err := iamPolicyClient.ListRoles(&listCustomRoleOptions)
	if err != nil {
		return fmt.Errorf("error retrieving custom roles: %w", err)
	}
	for _, r := range rolesList.CustomRoles {
		g.Resources = append(g.Resources, g.loadCustomRoles(*r.ID, *r.Name))
	}

	return nil
}
