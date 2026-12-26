// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"net/http"
	"os"
	"strconv"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/api/iamuum/iamuumv2"
	"github.com/IBM-Cloud/bluemix-go/api/usermanagement/usermanagementv2"
	"github.com/IBM-Cloud/bluemix-go/authentication"
	"github.com/IBM-Cloud/bluemix-go/client"
	bxhttp "github.com/IBM-Cloud/bluemix-go/http"
	"github.com/IBM-Cloud/bluemix-go/rest"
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
		normalizeResourceName("iam_user_policy", true),
		"ibm_iam_user_policy",
		"ibm",
		[]string{})
	return resources
}

func (g IAMGenerator) loadAccessGroups() func(grpID, grpName string) terraformutils.Resource {
	names := make(map[string]struct{})
	random := false
	return func(grpID, grpName string) terraformutils.Resource {
		names, random = getRandom(names, grpName, random)
		resources := terraformutils.NewSimpleResource(
			grpID,
			normalizeResourceName(grpName, random),
			"ibm_iam_access_group",
			"ibm",
			[]string{})
		return resources
	}
}

func (g IAMGenerator) loadServiceIDs() func(serviceID, grpName string) terraformutils.Resource {
	names := make(map[string]struct{})
	random := false
	return func(grpID, grpName string) terraformutils.Resource {
		names, random = getRandom(names, grpName, random)
		resources := terraformutils.NewSimpleResource(
			grpID,
			normalizeResourceName(grpName, random),
			"ibm_iam_service_id",
			"ibm",
			[]string{})
		return resources
	}
}

func (g IAMGenerator) loadAuthPolicies(policyID string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		policyID,
		normalizeResourceName("iam_authorization_policy", true),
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

func (g IAMGenerator) loadCustomRoles() func(roleID, roleName string) terraformutils.Resource {
	names := make(map[string]struct{})
	random := false
	return func(roleID, roleName string) terraformutils.Resource {
		names, random = getRandom(names, roleName, random)
		resources := terraformutils.NewSimpleResource(
			roleID,
			normalizeResourceName(roleName, random),
			"ibm_iam_custom_role",
			"ibm",
			[]string{})
		return resources
	}
}

func (g IAMGenerator) loadServicePolicies(serviceID, policyID string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", serviceID, policyID),
		normalizeResourceName("iam_service_policy", true),
		"ibm_iam_service_policy",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

func (g IAMGenerator) loadAccessGroupMembers() func(grpID string, dependsOn []string, grpName string) terraformutils.Resource {
	names := make(map[string]struct{})
	random := false
	return func(grpID string, dependsOn []string, grpName string) terraformutils.Resource {
		names, random = getRandom(names, grpName, random)
		resources := terraformutils.NewResource(
			fmt.Sprintf("%s/%s", grpID, grpID),
			normalizeResourceName(grpName, random),
			"ibm_iam_access_group_members",
			"ibm",
			map[string]string{},
			[]string{},
			map[string]interface{}{
				"depends_on": dependsOn,
			})
		return resources
	}
}

func (g IAMGenerator) loadAccessGroupPolicies(grpID, policyID string, dependsOn []string) terraformutils.Resource {
	resources := terraformutils.NewResource(
		fmt.Sprintf("%s/%s", grpID, policyID),
		normalizeResourceName("iam_access_group_policy", true),
		"ibm_iam_access_group_policy",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"depends_on": dependsOn,
		})
	return resources
}

func (g IAMGenerator) loadAccessGroupDynamicPolicies() func(grpID, ruleID, name string, dependsOn []string) terraformutils.Resource {
	names := make(map[string]struct{})
	random := false
	return func(grpID, ruleID, name string, dependsOn []string) terraformutils.Resource {
		names, random = getRandom(names, name, random)
		resources := terraformutils.NewResource(
			fmt.Sprintf("%s/%s", grpID, ruleID),
			normalizeResourceName(name, random),
			"ibm_iam_access_group_dynamic_rule",
			"ibm",
			map[string]string{},
			[]string{},
			map[string]interface{}{
				"depends_on": dependsOn,
			})
		return resources
	}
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
	return g.addServiceIDsAndAccountPolicies(accountID)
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
	config := sess.Config.Copy()
	if config.HTTPClient == nil {
		config.HTTPClient = bxhttp.NewHTTPClient(config)
	}
	refresher, err := authentication.NewIAMAuthRepository(config, &rest.Client{
		DefaultHeader: http.Header{"User-Agent": []string{bxhttp.UserAgent()}},
		HTTPClient:    config.HTTPClient,
	})
	if err != nil {
		return nil, err
	}
	endpoint, err := config.EndpointLocator.UserManagementEndpoint()
	if err != nil {
		return nil, err
	}
	config.Endpoint = &endpoint
	directory := client.New(config, bluemix.UserManagement, refresher)
	return cursorPages(func(next *string) ([]usermanagementv2.UserInfo, string, error) {
		path := "/v2/accounts/" + accountID + "/users"
		if next != nil {
			path = *next
		}
		var page struct {
			NextURL   string                      `json:"next_url"`
			Resources []usermanagementv2.UserInfo `json:"resources"`
		}
		response, err := directory.Get(path, &page) //nolint:bodyclose // The client reads and closes the body.
		if next == nil && response.StatusCode == http.StatusNotFound {
			return nil, "", nil
		}
		if err != nil {
			return nil, "", err
		}
		return page.Resources, page.NextURL, nil
	})
}

// sessionPolicyClient uses the endpoints configured for the session's own clients.
func sessionPolicyClient(sess *session.Session) (*iampolicymanagementv1.IamPolicyManagementV1, error) {
	policyURL, err := sess.Config.EndpointLocator.IAMPAPEndpoint()
	if err != nil {
		return nil, err
	}
	tokenURL, err := sess.Config.EndpointLocator.IAMEndpoint()
	if err != nil {
		return nil, err
	}
	return iampolicymanagementv1.NewIamPolicyManagementV1(&iampolicymanagementv1.IamPolicyManagementV1Options{
		URL: policyURL,
		Authenticator: &core.IamAuthenticator{
			ApiKey: sess.Config.BluemixAPIKey,
			URL:    tokenURL,
		},
	})
}

// listPolicies reads every page; IAM returns 50 policies at a time by default.
func listPolicies(client *iampolicymanagementv1.IamPolicyManagementV1, options iampolicymanagementv1.ListPoliciesOptions) ([]iampolicymanagementv1.PolicyTemplateMetaData, error) {
	return cursorPages(func(start *string) ([]iampolicymanagementv1.PolicyTemplateMetaData, string, error) {
		options.Start = start
		list, _, err := client.ListPolicies(&options)
		if err != nil {
			return nil, "", err
		}
		if list.Next == nil {
			return list.Policies, "", nil
		}
		return list.Policies, core.StringNilMapper(list.Next.Start), nil
	})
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

	agrps, err := iamuumClient.AccessGroup().List(accountID)
	if err != nil {
		return err
	}
	fnObjt := g.loadAccessGroups()
	agmfnObj := g.loadAccessGroupMembers()
	for _, group := range agrps {
		g.Resources = append(g.Resources, fnObjt(group.ID, group.Name))
		resourceName := g.Resources[len(g.Resources)-1:][0].ResourceName
		var dependsOn []string
		dependsOn = append(dependsOn,
			"ibm_iam_access_group."+resourceName)
		g.Resources = append(g.Resources, agmfnObj(group.ID, dependsOn, group.Name))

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
		dpfnObj := g.loadAccessGroupDynamicPolicies()
		for _, d := range dynamicPolicies {
			g.Resources = append(g.Resources, dpfnObj(group.ID, d.RuleID, d.Name, dependsOn))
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
		},
	}

	iamPolicyOptions := &iampolicymanagementv1.IamPolicyManagementV1Options{
		URL: envFallBack([]string{"IBMCLOUD_IAM_API_ENDPOINT"}, iamIDurl),
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
		},
	}

	iamIDClient, err := iamidentityv1.NewIamIdentityV1(iamOptions)
	if err != nil {
		return err
	}

	iamPolicyClient, err := iampolicymanagementv1.NewIamPolicyManagementV1(iamPolicyOptions)
	if err != nil {
		return err
	}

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
	return cursorPages(func(token *string) ([]iamidentityv1.ServiceID, string, error) {
		list, response, err := identity.ListServiceIds(&iamidentityv1.ListServiceIdsOptions{
			AccountID: &accountID, Pagesize: &pageSize, Pagetoken: token,
		})
		if err != nil {
			return nil, "", fmt.Errorf("[ERROR] Error listing Service Ids %w %s", err, response)
		}
		next, err := core.GetQueryParam(list.Next, "pagetoken")
		return list.Serviceids, core.StringNilMapper(next), err
	})
}

func (g *IAMGenerator) addServicePolicies(iamPolicyClient *iampolicymanagementv1.IamPolicyManagementV1, accountID string, services []iamidentityv1.ServiceID) error {
	servicefnObjt := g.loadServiceIDs()
	// loop through all service IDs and fetch policies correspponds to each service ID
	for _, service := range services {
		g.Resources = append(g.Resources, servicefnObjt(*service.ID, *service.Name))
		resourceName := g.Resources[len(g.Resources)-1:][0].ResourceName
		var dependsOn []string
		dependsOn = append(dependsOn,
			"ibm_iam_service_id."+resourceName)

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
	rolefnObjt := g.loadCustomRoles()
	for _, r := range rolesList.CustomRoles {
		g.Resources = append(g.Resources, rolefnObjt(*r.ID, *r.Name))
	}

	return nil
}
