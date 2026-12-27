//nolint:gosec // lint triage: legacy provider/API/security baseline is tracked in #175.
package ibm

import (
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/IBM/continuous-delivery-go-sdk/v2/cdtektonpipelinev2"
	"github.com/IBM/continuous-delivery-go-sdk/v2/cdtoolchainv2"
	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/iampolicymanagementv1"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type ToolchainGenerator struct {
	IBMService
}

type toolRef struct {
	model         cdtoolchainv2.ToolModel
	id, name      string
	toolchainAddr string
}

func (g ToolchainGenerator) loadToolchain(tcID string, tcName string) terraformutils.Resource {
	resource := terraformutils.NewSimpleResource(
		tcID,
		tcName,
		"ibm_cd_toolchain",
		"ibm",
		[]string{},
	)
	return resource
}

func (g ToolchainGenerator) loadTool(resourceType string, tID string, tName string, tcIDref string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		tID,
		tName,
		resourceType,
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"toolchain_id": tcIDref,
		})
	return resource
}

// Adds S2S authorization required by some integrations
func (g ToolchainGenerator) loadAuthPolicies(policyID string, tcIDref string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		policyID,
		normalizeResourceName("iam_authorization_policy", false),
		"ibm_iam_authorization_policy",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"source_resource_instance_id": tcIDref,
		})

	// Conflict parameters
	resource.IgnoreKeys = append(resource.IgnoreKeys,
		"^subject_attributes$",
		"^resource_attributes$",
		"^source_service_account$",
		"^transaction_id$",
	)
	return resource
}

func (g ToolchainGenerator) loadPL(plID string, plName string, plIDref string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		plID,
		plName,
		"ibm_cd_tekton_pipeline",
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"pipeline_id": plIDref,
		})
	return resource
}

func (g ToolchainGenerator) loadPLProp(resourceType string, pID string, pName string, plIDref string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		pID,
		pName,
		resourceType,
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"pipeline_id": plIDref,
		})
	return resource
}

func (g ToolchainGenerator) loadPLDef(resourceType string, pID string, pName string, plIDref string, tcID string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		pID,
		pName,
		resourceType,
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"pipeline_id":         plIDref,
			"toolchain_id_actual": tcID, // removed on PostConvertHook
		})
	return resource
}

func (g ToolchainGenerator) loadPLTrigProp(resourceType string, pID string, pName string, plIDref string, trigIDref string) terraformutils.Resource {
	resource := terraformutils.NewResource(
		pID,
		pName,
		resourceType,
		"ibm",
		map[string]string{},
		[]string{},
		map[string]interface{}{
			"pipeline_id": plIDref,
			"trigger_id":  trigIDref,
		})
	return resource
}

// readTool returns the resources of one tool. Tekton pipelines need a request.
func (g *ToolchainGenerator) readTool(ctx context.Context, ref toolRef) ([]terraformutils.Resource, error) {
	t, tID, tName, tcIDref := ref.model, ref.id, ref.name, ref.toolchainAddr
	toolType := *t.ToolTypeID
	var resources []terraformutils.Resource

	apiKey := os.Getenv("IC_API_KEY")

	// typical case. handle exceptional cases separately
	// maps tool_type_id to the terraform resource type
	supportedTools := map[string]string{
		"appconfig":           "ibm_cd_toolchain_tool_appconfig",
		"artifactory":         "ibm_cd_toolchain_tool_artifactory",
		"bitbucketgit":        "ibm_cd_toolchain_tool_bitbucketgit",
		"private_worker":      "ibm_cd_toolchain_tool_privateworker",
		"draservicebroker":    "ibm_cd_toolchain_tool_devopsinsights",
		"eventnotifications":  "ibm_cd_toolchain_tool_eventnotifications",
		"hostedgit":           "ibm_cd_toolchain_tool_hostedgit",
		"githubconsolidated":  "ibm_cd_toolchain_tool_githubconsolidated",
		"gitlab":              "ibm_cd_toolchain_tool_gitlab",
		"hashicorpvault":      "ibm_cd_toolchain_tool_hashicorpvault",
		"jenkins":             "ibm_cd_toolchain_tool_jenkins",
		"jira":                "ibm_cd_toolchain_tool_jira",
		"keyprotect":          "ibm_cd_toolchain_tool_keyprotect",
		"nexus":               "ibm_cd_toolchain_tool_nexus",
		"customtool":          "ibm_cd_toolchain_tool_custom",
		"saucelabs":           "ibm_cd_toolchain_tool_saucelabs",
		"secretsmanager":      "ibm_cd_toolchain_tool_secretsmanager",
		"security_compliance": "ibm_cd_toolchain_tool_securitycompliance",
		"slack":               "ibm_cd_toolchain_tool_slack",
		"sonarqube":           "ibm_cd_toolchain_tool_sonarqube",
	}

	if resourceType, ok := supportedTools[toolType]; ok {
		resources = append(resources, g.loadTool(resourceType, tID, tName, tcIDref))
	} else {
		switch toolType {
		case "pipeline":
			// Classic pipelines cannot be created using Terraform
			if t.Parameters["type"] != "tekton" {
				fmt.Println("......! Only Tekton pipelines are supported in Terraform", toolType)
				return append(resources, g.loadTool("ibm_cd_toolchain_tool_pipeline", tID, tName+"--classic", tcIDref)), nil
			}

			resources = append(resources, g.loadTool("ibm_cd_toolchain_tool_pipeline", tID, tName+"--tekton", tcIDref))

			plID := *(t.ID)
			plName := tName

			plIDref := fmt.Sprintf("${ibm_cd_toolchain_tool_pipeline.tfer--%s--tekton.tool_id}", tName)

			resources = append(resources, g.loadPL(plID, plName, plIDref))

			// Get pipeline
			cdTektonPipelineServiceOptions := &cdtektonpipelinev2.CdTektonPipelineV2Options{
				Authenticator: &core.IamAuthenticator{
					ApiKey: apiKey,
				},
			}

			cdTektonPipelineService, err := cdtektonpipelinev2.NewCdTektonPipelineV2UsingExternalConfig(cdTektonPipelineServiceOptions)
			if err != nil {
				return nil, fmt.Errorf("read Tekton pipeline %q: %w", plID, err)
			}
			if err := useRegion(cdTektonPipelineService, "IBMCLOUD_TEKTON_PIPELINE_ENDPOINT", cdtektonpipelinev2.DefaultServiceURL, g.Args["region"].(string), cdtektonpipelinev2.GetServiceURLForRegion); err != nil {
				return nil, err
			}

			getTektonPipelineOptions := cdTektonPipelineService.NewGetTektonPipelineOptions(plID)

			tektonPipeline, _, err := cdTektonPipelineService.GetTektonPipelineWithContext(ctx, getTektonPipelineOptions)
			if err != nil {
				return nil, fmt.Errorf("read Tekton pipeline %q: %w", plID, err)
			}

			// Definitions
			for _, def := range tektonPipeline.Definitions {
				defID := fmt.Sprintf("%s/%s", plID, *(def.ID))
				defName := normalizeResourceName("definition", false)

				resources = append(resources, g.loadPLDef("ibm_cd_tekton_pipeline_definition", defID, defName, plIDref, plID))
			}

			// Properties
			for _, prop := range tektonPipeline.Properties {
				pID := fmt.Sprintf("%s/%s", plID, *(prop.Name))
				pName := normalizeResourceName(*(prop.Name), false)

				resources = append(resources, g.loadPLProp("ibm_cd_tekton_pipeline_property", pID, pName, plIDref))
			}

			// Triggers
			for _, trig := range tektonPipeline.Triggers {
				trigger := trig.(*cdtektonpipelinev2.Trigger)

				trigID := fmt.Sprintf("%s/%s", plID, *(trigger.ID))
				trigName := normalizeResourceName(*(trigger.Name), false) + "_" + *trigger.ID

				resources = append(resources, g.loadPLProp("ibm_cd_tekton_pipeline_trigger", trigID, trigName, plIDref))

				// Trigger Properties
				for _, trigp := range trigger.Properties {
					trigpID := fmt.Sprintf("%s/%s", trigID, *(trigp.Name))
					trigpName := normalizeResourceName(*(trigp.Name), false)

					trigIDref := fmt.Sprintf("${ibm_cd_tekton_pipeline_trigger.tfer--%s.trigger_id}", trigName)

					resources = append(resources, g.loadPLTrigProp("ibm_cd_tekton_pipeline_trigger_property", trigpID, trigpName, plIDref, trigIDref))
				}
			}
		case "pagerduty":
			// If this integration is misconfigured, it lacks the necessary fields to work in Terraform
			if *(t.State) == "configured" {
				resources = append(resources, g.loadTool("ibm_cd_toolchain_tool_pagerduty", tID, tName, tcIDref))
			}
		default:
			fmt.Println("......! Unknown tool type", toolType)
		}
	}
	return resources, nil
}

// Called within InitResources when IBM_CD_TOOLCHAIN_INCLUDE_S2S is set
func getS2SPolicies(sess *session.Session, targetTcID string) (map[string][]iampolicymanagementv1.PolicyTemplateMetaData, error) {
	apiKey := os.Getenv("IC_API_KEY")

	emptyPolicies := map[string][]iampolicymanagementv1.PolicyTemplateMetaData{}

	iamPolicyOptions := &iampolicymanagementv1.IamPolicyManagementV1Options{
		URL: "https://iam.cloud.ibm.com",
		Authenticator: &core.IamAuthenticator{
			ApiKey: apiKey,
		},
	}

	iamPolicyClient, err := iampolicymanagementv1.NewIamPolicyManagementV1(iamPolicyOptions)
	if err != nil {
		return emptyPolicies, err
	}

	userInfo, err := fetchUserDetails(sess, 2)
	if err != nil {
		return emptyPolicies, err
	}
	accountID := userInfo.userAccount

	authPolicies, err := listPolicies(iamPolicyClient, iampolicymanagementv1.ListPoliciesOptions{
		AccountID: core.StringPtr(accountID),
		Type:      core.StringPtr("authorization"),
	})
	if err != nil {
		return emptyPolicies, fmt.Errorf("error retrieving authorization policy: %w", err)
	}

	s2sPolicies := map[string][]iampolicymanagementv1.PolicyTemplateMetaData{} // map of toolchain id to s2s policies under it

	for _, ap := range authPolicies {
		for _, a := range ap.Subjects[0].Attributes {
			if *(a.Name) != "serviceInstance" {
				continue
			}
			if (targetTcID != "" && *(a.Value) == targetTcID) || targetTcID == "" {
				// get s2s policies for target toolchain
				if _, ok := s2sPolicies[*(a.Value)]; !ok {
					s2sPolicies[*(a.Value)] = []iampolicymanagementv1.PolicyTemplateMetaData{}
				}
				s2sPolicies[*(a.Value)] = append(s2sPolicies[*(a.Value)], ap)
			}
		}
	}
	return s2sPolicies, nil
}

func (g *ToolchainGenerator) InitResources() error {
	return g.InitResourcesContext(context.Background())
}

func (g *ToolchainGenerator) InitResourcesContext(ctx context.Context) error {
	region := g.Args["region"].(string)

	targetTcID := os.Getenv("IBM_CD_TOOLCHAIN_TARGET")
	if err := validateCDToolchainTarget(); err != nil {
		return err
	}

	apiKey := os.Getenv("IC_API_KEY")
	if apiKey == "" {
		return errMissingICAPIKey
	}

	bmxConfig := &bluemix.Config{
		BluemixAPIKey: apiKey,
		Region:        region,
	}

	sess, err := session.New(bmxConfig)
	if err != nil {
		return err
	}

	err = authenticateAPIKey(sess)
	if err != nil {
		return err
	}

	tcInstances, err := serviceInstances(sess, "toolchain")
	if err != nil {
		return err
	}

	// Get s2s policies
	s2sPolicies := map[string][]iampolicymanagementv1.PolicyTemplateMetaData{}

	includeS2S := os.Getenv("IBM_CD_TOOLCHAIN_INCLUDE_S2S")
	if includeS2S != "" {
		s2sPolicies, err = getS2SPolicies(sess, targetTcID)
		if err != nil {
			return err
		}
	}

	var toolRefs []toolRef

	// Iterate over toolchains to get tools
	for _, tc := range tcInstances {
		// Get toolchain ids, double-checking if they are valid
		crnSplit := strings.Split(tc.ID, ":")
		if len(crnSplit) < 8 {
			fmt.Println("received invalid CRN format from Resource Controller, skipping...")
			continue
		}

		tcID := crnSplit[7]

		if !cdToolchainTargetGUIDPattern.MatchString(tcID) {
			fmt.Println("received invalid CRN format from Resource Controller, skipping...")
			continue
		}

		if targetTcID != "" && tcID != targetTcID {
			continue
		}

		if tc.RegionID == region {
			tcName := normalizeResourceName(tc.Name, false) + "_" + tcID
			toolchain := g.loadToolchain(tcID, tcName)
			tcIDref := "${" + toolchain.InstanceInfo.Id + ".id}"

			g.Resources = append(g.Resources, toolchain)

			fmt.Println("=== FOUND TOOLCHAIN", tcID, "WITH NAME", tcName)

			// Get tools
			toolchainClientOptions := &cdtoolchainv2.CdToolchainV2Options{
				Authenticator: &core.IamAuthenticator{
					ApiKey: apiKey,
				},
			}

			toolchainClient, err := cdtoolchainv2.NewCdToolchainV2UsingExternalConfig(toolchainClientOptions)
			if err != nil {
				return err
			}

			if err := useRegion(toolchainClient, "IBMCLOUD_TOOLCHAIN_ENDPOINT", cdtoolchainv2.DefaultServiceURL, region, cdtoolchainv2.GetServiceURLForRegion); err != nil {
				return err
			}

			tools, err := listTools(toolchainClient, tcID)
			if err != nil {
				return fmt.Errorf("listing tools for toolchain %s: %w", tcID, err)
			}

			if includeS2S != "" {
				// Add toolchain's s2s policies (some tools require it)
				for _, pol := range s2sPolicies[tcID] {
					g.Resources = append(g.Resources, g.loadAuthPolicies(*(pol.ID), tcIDref))
				}
			}

			for _, t := range tools {
				toolType := *(t.ToolTypeID)
				tID := fmt.Sprintf("%s/%s", tcID, *(t.ID))

				// Name won't always exist in Parameters
				var tName string

				if t.Parameters["name"] != nil {
					tName = normalizeResourceName(t.Parameters["name"].(string), false)
				} else {
					tName = normalizeResourceName(toolType, false)
				}

				tName += "_" + *t.ID
				toolRefs = append(toolRefs, toolRef{t, tID, tName, tcIDref})
			}
		}
	}
	toolResources, err := readEach(ctx, toolRefs, g.readTool)
	if err != nil {
		return err
	}
	g.Resources = append(g.Resources, slices.Concat(toolResources...)...)
	sort.Slice(g.Resources, func(i, j int) bool {
		a, b := &g.Resources[i], &g.Resources[j]
		if a.InstanceInfo.Type == b.InstanceInfo.Type {
			return a.InstanceState.ID < b.InstanceState.ID
		}
		return a.InstanceInfo.Type < b.InstanceInfo.Type
	})
	return g.finishInventory()
}

func listTools(client *cdtoolchainv2.CdToolchainV2, id string) ([]cdtoolchainv2.ToolModel, error) {
	options := client.NewListToolsOptions(id)
	options.SetLimit(150)
	return cursorPages(func(start *string) (page[cdtoolchainv2.ToolModel], error) {
		options.Start = start
		list, _, err := client.ListTools(options)
		if err != nil || list == nil {
			return page[cdtoolchainv2.ToolModel]{}, pageError(err)
		}
		p := page[cdtoolchainv2.ToolModel]{items: list.Tools, total: list.TotalCount}
		if list.Next != nil {
			p.next, err = startToken(list.Next.Start, list.Next.Href)
		}
		return p, err
	}, func(item *cdtoolchainv2.ToolModel) *string { return item.ID })
}

// Collect worker IDs for TektonPipelinePostProcess
func (g *ToolchainGenerator) updateWorkerIDs(i int, res terraformutils.Resource, workerIDs map[string]string) {
	resID := g.Resources[i].InstanceState.ID
	wkrIDSplit := strings.Split(resID, "/")
	if resID == "" || len(wkrIDSplit) != 2 {
		return
	}
	workerID := wkrIDSplit[1]
	workerIDs[workerID] = res.InstanceInfo.ResourceAddress().String()
}

// Collect repos for TektonDefinitionPostProcess
func (g *ToolchainGenerator) updateRepos(i int, res terraformutils.Resource, repos map[string](map[string]string)) {
	params, ok := g.Resources[i].Item["parameters"].([]interface{})
	if !ok || len(params) == 0 {
		return
	}
	paramsMap, ok := params[0].(map[string]interface{})
	if !ok {
		return
	}
	if tcID, ok := g.Resources[i].InstanceState.Attributes["toolchain_id"]; ok {
		if repos[tcID] == nil {
			repos[tcID] = make(map[string]string)
		}
		repos[tcID][paramsMap["repo_url"].(string)] = res.InstanceInfo.ResourceAddress().String()
	}
}

// toolCredentials lists the credential parameters by tool. All of them are
// required, or cannot be left out without removing the stored credential.
var toolCredentials = map[string][]string{
	"artifactory":        {"token"},
	"githubconsolidated": {"api_token", "github_app_credential_private_key"},
	"gitlab":             {"api_token"},
	"hashicorpvault":     {"password", "role_id", "secret_id", "token"},
	"hostedgit":          {"api_token"},
	"jenkins":            {"api_token"},
	"jira":               {"api_token"},
	"nexus":              {"token"},
	"pagerduty":          {"service_key"},
	"privateworker":      {"worker_queue_credentials"},
	"saucelabs":          {"access_key"},
	"securitycompliance": {"scc_api_key"},
	"slack":              {"webhook"},
	"sonarqube":          {"user_password"},
}

// secretReference names a secret in Key Protect, Secrets Manager or Vault.
func secretReference(value string) bool {
	return strings.HasPrefix(value, "{vault::") || strings.HasPrefix(value, "ref://") || strings.HasPrefix(value, "crn:")
}

// skipToolCredentials drops tools with a credential that is not a reference.
// The API returns a hash of it. An update sends only changed arguments, but
// Terraform would store the hash as the credential when it recreates the tool.
// The provider accepts the credential in place of its hash without a change,
// so a tool that is requested by its ID is imported for the user to complete.
func (g *ToolchainGenerator) skipToolCredentials() error {
	for _, tool := range slices.Sorted(maps.Keys(toolCredentials)) {
		fields, kind := toolCredentials[tool], "ibm_cd_toolchain_tool_"+tool
		if g.RequestedByID(kind) {
			continue
		}
		err := g.SkipRefreshed(importreport.ReasonCredential, kind, hashedCredential, func(r *terraformutils.Resource) bool {
			return slices.ContainsFunc(fields, func(field string) bool { return holdsHash(r, "parameters."+field) })
		})
		if err != nil {
			return err
		}
	}
	return nil
}

const (
	hashedCredential = "IBM Cloud returns only a hash of its credential, which Terraform would store when it recreates the resource; use a secret reference, or select it by ID and replace the hash"
	hashedSecret     = "IBM Cloud returns only a hash of its secret, which an update could store; use a secret reference"
)

func holdsHash(r *terraformutils.Resource, path string) bool {
	return slices.ContainsFunc(terraformutils.WalkAndGet(path, r.Item), func(value any) bool {
		text := fmt.Sprint(value)
		return text != "" && !secretReference(text)
	})
}

// skipTektonSecrets drops secure properties and webhook triggers in the same
// case, even if they are requested: an update sends the whole property or
// secret. A trigger property refers to its trigger, so it cannot be imported
// without it.
func (g *ToolchainGenerator) skipTektonSecrets() error {
	const trigger, triggerProperty = "ibm_cd_tekton_pipeline_trigger", "ibm_cd_tekton_pipeline_trigger_property"
	secure := func(r *terraformutils.Resource) bool { return r.Item["type"] == "secure" && holdsHash(r, "value") }
	for _, kind := range []string{"ibm_cd_tekton_pipeline_property", triggerProperty} {
		if err := g.SkipRefreshed(importreport.ReasonCredential, kind, hashedSecret, secure); err != nil {
			return err
		}
	}
	if err := g.SkipRefreshed(importreport.ReasonCredential, trigger, hashedSecret, func(r *terraformutils.Resource) bool { return holdsHash(r, "secret.value") }); err != nil {
		return err
	}
	imported := map[string]bool{}
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == trigger {
			imported[r.InstanceState.Attributes["trigger_id"]] = true
		}
	}
	return g.SkipRefreshed(importreport.ReasonCredential, triggerProperty, "its trigger is not imported", func(r *terraformutils.Resource) bool {
		return !imported[r.InstanceState.Attributes["trigger_id"]]
	})
}

func (g *ToolchainGenerator) PostConvertHook() error {
	if err := g.skipToolCredentials(); err != nil {
		return err
	}
	if err := g.skipTektonSecrets(); err != nil {
		return err
	}
	workerIDs := map[string]string{}
	repos := map[string](map[string]string){}
	tools := map[string]string{}

	for i, res := range g.Resources {
		switch res.InstanceInfo.Type {
		case "ibm_cd_toolchain_tool_privateworker":
			g.updateWorkerIDs(i, res, workerIDs)
		case "ibm_cd_toolchain_tool_bitbucketgit", "ibm_cd_toolchain_tool_hostedgit",
			"ibm_cd_toolchain_tool_gitlab", "ibm_cd_toolchain_tool_githubconsolidated":
			g.updateRepos(i, res, repos)
		}

		// Collect tools for TektonPropertyPostProcess
		if strings.HasPrefix(res.InstanceInfo.Type, "ibm_cd_toolchain_tool_") {
			if tID, ok := g.Resources[i].InstanceState.Attributes["tool_id"]; ok {
				tools[tID] = res.InstanceInfo.ResourceAddress().String()
			}
		}
	}

	for i, res := range g.Resources {
		switch res.InstanceInfo.Type {
		case "ibm_cd_tekton_pipeline":
			g.TektonPipelinePostProcess(i, res, workerIDs)

		case "ibm_cd_tekton_pipeline_definition":
			g.TektonDefinitionPostProcess(i, res, repos)

		case "ibm_cd_tekton_pipeline_property":
			g.TektonPropertyPostProcess(i, res, tools)

		case "ibm_cd_tekton_pipeline_trigger_property":
			g.TektonPropertyPostProcess(i, res, tools)

		case "ibm_cd_toolchain_tool_jenkins":
			// The webhook URL is a credential. It is computed, and the provider
			// never sends it.
			if err := g.Resources[i].RemoveAttribute("parameters.webhook_url"); err != nil {
				return err
			}

		case "ibm_cd_toolchain_tool_bitbucketgit":
			g.GitRepositoryPostProcess(i, res)

		case "ibm_cd_toolchain_tool_hostedgit":
			g.GitRepositoryPostProcess(i, res)

		case "ibm_cd_toolchain_tool_gitlab":
			g.GitRepositoryPostProcess(i, res)

		case "ibm_cd_toolchain_tool_githubconsolidated":
			g.GitRepositoryPostProcess(i, res)
		}
	}

	return nil
}

// PostConvertHook helper to add private workers refs to tekton pipelines
func (g *ToolchainGenerator) TektonPipelinePostProcess(i int, _ terraformutils.Resource, workerIDs map[string]string) {
	worker, ok := g.Resources[i].Item["worker"].([]interface{})
	if !ok {
		return
	}
	workerMap, ok := worker[0].(map[string]interface{})
	if !ok {
		return
	}
	plWorkerID := workerMap["id"]
	if plWorkerID == nil || plWorkerID == "public" {
		return
	}
	if wkr, ok := workerIDs[plWorkerID.(string)]; ok {
		workerMap["id"] = fmt.Sprintf("${%s.tool_id}", wkr)
		return
	}
}

// PostConvertHook helper to add repo depends_on to tekton pipeline definitions
func (g *ToolchainGenerator) TektonDefinitionPostProcess(i int, _ terraformutils.Resource, repos map[string](map[string]string)) {
	defSource, ok := g.Resources[i].Item["source"].([]interface{})
	if !ok || len(defSource) == 0 {
		return
	}
	defSourceMap, ok := defSource[0].(map[string]interface{})
	if !ok {
		return
	}
	defProps, ok := defSourceMap["properties"].([]interface{})
	if !ok || len(defProps) == 0 {
		return
	}
	defPropsMap, ok := defProps[0].(map[string]interface{})
	if !ok {
		return
	}
	tcID, ok := g.Resources[i].Item["toolchain_id_actual"]
	if !ok {
		return
	}
	if repo, ok := repos[tcID.(string)][defPropsMap["url"].(string)]; ok {
		g.Resources[i].Item["depends_on"] = []string{repo}
	}
	delete(g.Resources[i].Item, "toolchain_id_actual")
}

// PostConvertHook helper to add tool refs to tekton pipeline properties and additional escape appconfig substitution
func (g *ToolchainGenerator) TektonPropertyPostProcess(i int, res terraformutils.Resource, tools map[string]string) {
	target, ok := g.Resources[i].Item["value"].(string)
	if !ok {
		return
	}

	// escape appconfig values -- ${...} is interpreted as a template in terraform
	g.Resources[i].Item["value"] = strings.ReplaceAll(g.Resources[i].Item["value"].(string), "${", "$${")

	// add tool integration ref to tekton definitions
	if g.Resources[i].Item["type"] != "integration" {
		return
	}

	if tool, ok := tools[target]; ok {
		g.Resources[i].Item["value"] = fmt.Sprintf("${%s.tool_id}", tool)
		return
	}
	fmt.Println("......! Could not link pipeline property of type integration:", res.InstanceInfo.ResourceAddress().String())
}

// PostConvertHook helper to generate initialization block and remove computed values for git repo resources
func (g *ToolchainGenerator) GitRepositoryPostProcess(i int, res terraformutils.Resource) {
	// Handle Initialization args
	params, ok := g.Resources[i].Item["parameters"].([]interface{})
	if !ok || len(params) == 0 {
		return
	}
	paramsMap, ok := params[0].(map[string]interface{})
	if !ok {
		return
	}
	initMap := map[string]interface{}{}

	initMap["git_id"] = paramsMap["git_id"]
	initMap["type"] = paramsMap["type"] // this will always be "link"
	initMap["repo_url"] = paramsMap["repo_url"]
	initMap["private_repo"] = paramsMap["private_repo"]

	// additional parameters
	switch res.InstanceInfo.Type {
	case "ibm_cd_toolchain_tool_githubconsolidated":
		initMap["blind_connection"] = paramsMap["blind_connection"]
		initMap["auto_init"] = paramsMap["auto_init"]
	case "ibm_cd_toolchain_tool_gitlab":
		initMap["blind_connection"] = paramsMap["blind_connection"]
	}

	// The parser drops empty arguments.
	maps.DeleteFunc(initMap, func(_ string, value interface{}) bool { return value == nil })

	// add to initialization accordingly
	g.Resources[i].Item["initialization"] = initMap

	// add missing initialization to terraform state attributes
	g.Resources[i].InstanceState.Attributes["initialization.#"] = "1"
	for key, val := range initMap {
		g.Resources[i].InstanceState.Attributes["initialization.0."+key] = val.(string)
	}

	// only include non-computed parameters
	includeParams := []string{"api_token", "auth_type", "enable_traceability", "integration_owner", "toolchain_issues_enabled"}

	for key := range paramsMap {
		if !slices.Contains(includeParams, key) {
			delete(g.Resources[i].Item["parameters"].([]interface{})[0].(map[string]interface{}), key)
			delete(g.Resources[i].InstanceState.Attributes, key)
		}
	}
}
