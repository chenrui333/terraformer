// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	"github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/terraformerstring"
)

const (
	apiGatewayAccountResourceType              = "aws_api_gateway_account"
	apiGatewayBasePathMappingResourceType      = "aws_api_gateway_base_path_mapping"
	apiGatewayClientCertificateResourceType    = "aws_api_gateway_client_certificate"
	apiGatewayDocumentationVersionResourceType = "aws_api_gateway_documentation_version"
	apiGatewayRequestValidatorResourceType     = "aws_api_gateway_request_validator"
	apiGatewayResourceResourceType             = "aws_api_gateway_resource"
	apiGatewayUsagePlanKeyResourceType         = "aws_api_gateway_usage_plan_key"
	apiGatewayEmptyBasePathMappingValue        = "(none)"
	apiGatewayResourceIDSeparator              = "/"
)

var (
	apiGatewayAllowEmptyValues = []string{"tags.", "base_path", "parent_id", "path_part"}

	// All of these come from the same GetResources pages.
	apiGatewayMethodTypes = []string{
		"api_gateway_resource", "api_gateway_method", "api_gateway_method_response",
		"api_gateway_integration", "api_gateway_integration_response",
	}
	apiGatewayRestAPIChildTypes = []string{
		"api_gateway_stage", "api_gateway_model", "api_gateway_gateway_response",
		"api_gateway_documentation_part", "api_gateway_documentation_version",
		"api_gateway_authorizer", "api_gateway_request_validator",
	}
)

type APIGatewayGenerator struct {
	AWSService
	acceptedRestAPIIDs map[string]struct{}
}

func (g *APIGatewayGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	return g.discover(apigateway.NewFromConfig(config))
}

func (g *APIGatewayGenerator) discover(svc *apigateway.Client) error {
	for _, loader := range []struct {
		types []string
		load  func(*apigateway.Client) error
	}{
		{[]string{"api_gateway_account"}, g.loadAccount},
		{[]string{"api_gateway_client_certificate"}, g.loadClientCertificates},
		{slices.Concat([]string{"api_gateway_rest_api"}, apiGatewayMethodTypes, apiGatewayRestAPIChildTypes), g.loadRestApis},
		{[]string{"api_gateway_base_path_mapping"}, g.loadDomainBasePathMappings},
		{[]string{"api_gateway_vpc_link"}, g.loadVpcLinks},
		{[]string{"api_gateway_usage_plan", "api_gateway_usage_plan_key"}, g.loadUsagePlans},
		{[]string{"api_gateway_api_key"}, g.loadAPIKeys},
	} {
		if !g.wants(loader.types...) {
			continue
		}
		if err := loader.load(svc); err != nil {
			return fmt.Errorf("discovering %s: %w", loader.types[0], err)
		}
	}
	return nil
}

// A REST API filter scopes the children of the API and is not a request for
// that type alone. Every other typed filter narrows discovery to its type.
func (g *APIGatewayGenerator) wants(types ...string) bool {
	narrowing := slices.DeleteFunc(slices.Clone(g.Filter), func(f terraformutils.ResourceFilter) bool {
		return normalizeAWSFilterServiceName(f.ServiceName) == "api_gateway_rest_api"
	})
	return awsWantsTypes(narrowing, "api_gateway_", types...) ||
		(len(narrowing) != len(g.Filter) && slices.Contains(types, "api_gateway_rest_api"))
}

func (g *APIGatewayGenerator) wantsChild(restAPIID string, types ...string) bool {
	return slices.ContainsFunc(types, func(kind string) bool {
		return g.wants(kind) && awsParentFilterAllows(g.Filter, kind, "rest_api_id", restAPIID)
	})
}

// Provider IDs omit the parent: one API key can join several usage plans.
func (g *APIGatewayGenerator) InitialCleanup() {
	g.Resources = awsFilterResources(g.Filter, g.Resources, true)
}

func (g *APIGatewayGenerator) PostRefreshCleanup() {
	g.Resources = awsFilterResources(g.Filter, g.Resources, false)
}

func (g *APIGatewayGenerator) PostConvertHook() error {
	g.dropAPIGatewayCredentials()
	for i := range g.Resources {
		r := &g.Resources[i]
		switch r.InstanceInfo.Type {
		case "aws_api_gateway_api_key", apiGatewayUsagePlanKeyResourceType:
			// Refresh reads the key material. It is optional or computed, so
			// a null value still plans no change.
			if err := r.RemoveAttribute("value"); err != nil {
				return err
			}
		case "aws_api_gateway_rest_api":
			if err := normalizeAWSResourceTimeouts(r); err != nil {
				return err
			}
		}
	}
	// Mapping templates, URIs and policies use ${...} for their own variables.
	terraformutils.EscapeResourceLiterals(g.Resources)
	removeComputedTags(g.Resources)
	return nil
}

func (g *APIGatewayGenerator) loadRestApis(svc *apigateway.Client) error {
	children := []struct {
		types []string
		load  func(*apigateway.Client, *string) error
	}{
		{[]string{"api_gateway_stage"}, g.loadStages},
		{apiGatewayMethodTypes, g.loadResources},
		{[]string{"api_gateway_model"}, g.loadModels},
		{[]string{"api_gateway_gateway_response"}, g.loadResponses},
		{[]string{"api_gateway_documentation_part"}, g.loadDocumentationParts},
		{[]string{"api_gateway_documentation_version"}, g.loadDocumentationVersions},
		{[]string{"api_gateway_authorizer"}, g.loadAuthorizers},
		{[]string{"api_gateway_request_validator"}, g.loadRequestValidators},
	}
	emit := g.wants("api_gateway_rest_api")
	seen := awsPageTokens{}
	p := apigateway.NewGetRestApisPaginator(svc, &apigateway.GetRestApisInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetRestApis", page.Position, false); err != nil {
			return err
		}
		for _, restAPI := range page.Items {
			if g.shouldFilterRestAPI(restAPI) {
				continue
			}
			restAPIID := StringValue(restAPI.Id)
			if restAPIID == "" {
				continue
			}
			restAPIName := StringValue(restAPI.Name)
			if restAPIName == "" {
				restAPIName = restAPIID
			}
			g.rememberAcceptedRestAPIID(restAPIID)
			if emit {
				g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewSimpleResource(
					restAPIID,
					restAPIID+"_"+restAPIName,
					"aws_api_gateway_rest_api",
					"aws",
					apiGatewayAllowEmptyValues), restAPIID))
			}
			for _, child := range children {
				if !g.wantsChild(restAPIID, child.types...) {
					continue
				}
				if err := child.load(svc, restAPI.Id); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (g *APIGatewayGenerator) shouldFilterRestAPI(restAPI types.RestApi) bool {
	for _, filter := range g.Filter {
		if filter.FieldPath == "id" && filter.IsApplicable("api_gateway_rest_api") {
			if !terraformerstring.ContainsString(filter.AcceptableValues, StringValue(restAPI.Id)) {
				return true
			}
			continue
		}
		if strings.HasPrefix(filter.FieldPath, "tags.") && filter.IsApplicable("api_gateway_rest_api") {
			tagName := strings.Replace(filter.FieldPath, "tags.", "", 1)
			if val, ok := restAPI.Tags[tagName]; ok {
				if !terraformerstring.ContainsString(filter.AcceptableValues, val) {
					return true
				}
			} else {
				return true
			}
		}
	}
	return false
}

func (g *APIGatewayGenerator) hasRestAPIFilter() bool {
	for _, filter := range g.Filter {
		if filter.IsApplicable("api_gateway_rest_api") &&
			(filter.FieldPath == "id" || strings.HasPrefix(filter.FieldPath, "tags.")) {
			return true
		}
	}
	return false
}

func (g *APIGatewayGenerator) rememberAcceptedRestAPIID(restAPIID string) {
	if restAPIID == "" {
		return
	}
	if g.acceptedRestAPIIDs == nil {
		g.acceptedRestAPIIDs = map[string]struct{}{}
	}
	g.acceptedRestAPIIDs[restAPIID] = struct{}{}
}

func (g *APIGatewayGenerator) shouldFilterBasePathMapping(mapping types.BasePathMapping) bool {
	if !g.hasRestAPIFilter() {
		return false
	}
	restAPIID := StringValue(mapping.RestApiId)
	if restAPIID == "" {
		return true
	}
	_, ok := g.acceptedRestAPIIDs[restAPIID]
	return !ok
}

func (g *APIGatewayGenerator) loadAccount(svc *apigateway.Client) error {
	output, err := svc.GetAccount(context.TODO(), &apigateway.GetAccountInput{})
	if err != nil {
		return err
	}
	cloudwatchRoleARN := ""
	if output != nil {
		cloudwatchRoleARN = StringValue(output.CloudwatchRoleArn)
	}
	if cloudwatchRoleARN == "" {
		return nil
	}
	accountID, ok := apiGatewayAccountIDFromRoleARN(cloudwatchRoleARN)
	if !ok {
		log.Printf("Skipping API Gateway account: unable to parse account ID from CloudWatch role ARN %q", cloudwatchRoleARN)
		g.CountObjects(importreport.ReasonUnsupported, "aws_api_gateway_account", 1)
		return nil
	}
	if resource, ok := newAPIGatewayAccountResource(accountID, output); ok {
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *APIGatewayGenerator) loadStages(svc *apigateway.Client, restAPIID *string) error {
	output, err := svc.GetStages(context.TODO(), &apigateway.GetStagesInput{
		RestApiId: restAPIID,
	})
	if err != nil {
		return err
	}
	for _, stage := range output.Item {
		stageName := StringValue(stage.StageName)
		if stageName == "" {
			continue
		}
		stageID := *restAPIID + "/" + stageName
		g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewSimpleResource(
			stageID,
			stageID,
			"aws_api_gateway_stage",
			"aws",
			apiGatewayAllowEmptyValues,
		), stageID))
	}
	return nil
}

func (g *APIGatewayGenerator) loadResources(svc *apigateway.Client, restAPIID *string) error {
	// Embedded methods include their integrations and responses. Without
	// them every method costs two more calls against the control plane quota.
	p := apigateway.NewGetResourcesPaginator(svc, &apigateway.GetResourcesInput{
		RestApiId: restAPIID,
		Embed:     []string{"methods"},
		Limit:     aws.Int32(500),
	})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetResources", page.Position, false); err != nil {
			return err
		}
		for _, resource := range page.Items {
			if g.wantsChild(StringValue(restAPIID), "api_gateway_resource") {
				if tfResource, ok := newAPIGatewayResourceResource(StringValue(restAPIID), resource); ok {
					g.Resources = append(g.Resources, tfResource)
				}
			}
			g.addResourceMethods(StringValue(restAPIID), resource)
		}
	}
	return nil
}

func (g *APIGatewayGenerator) loadModels(svc *apigateway.Client, restAPIID *string) error {
	p := apigateway.NewGetModelsPaginator(svc, &apigateway.GetModelsInput{
		RestApiId: restAPIID,
	})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetModels", page.Position, false); err != nil {
			return err
		}
		for _, model := range page.Items {
			resourceID := *restAPIID + "/" + *model.Id
			g.Resources = append(g.Resources, terraformutils.NewResource(
				resourceID,
				resourceID,
				"aws_api_gateway_model",
				"aws",
				map[string]string{
					"name":         StringValue(model.Name),
					"content_type": StringValue(model.ContentType),
					"schema":       StringValue(model.Schema),
					"rest_api_id":  StringValue(restAPIID),
				},
				apiGatewayAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func (g *APIGatewayGenerator) addResourceMethods(restAPIID string, resource types.Resource) {
	resourceID := StringValue(resource.Id)
	if resourceID == "" {
		return
	}
	add := func(kind string, parts ...string) {
		if !g.wantsChild(restAPIID, kind) {
			return
		}
		id := strings.Join(append([]string{restAPIID, resourceID}, parts...), apiGatewayResourceIDSeparator)
		g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewSimpleResource(
			id, id, "aws_"+kind, "aws", apiGatewayAllowEmptyValues,
		), id))
	}
	for _, httpMethod := range slices.Sorted(maps.Keys(resource.ResourceMethods)) {
		method := resource.ResourceMethods[httpMethod]
		add("api_gateway_method", httpMethod)
		for _, status := range slices.Sorted(maps.Keys(method.MethodResponses)) {
			add("api_gateway_method_response", httpMethod, status)
		}
		if method.MethodIntegration == nil {
			continue
		}
		add("api_gateway_integration", httpMethod)
		for _, status := range slices.Sorted(maps.Keys(method.MethodIntegration.IntegrationResponses)) {
			add("api_gateway_integration_response", httpMethod, status)
		}
	}
}

func (g *APIGatewayGenerator) loadResponses(svc *apigateway.Client, restAPIID *string) error {
	var position *string
	seen := awsPageTokens{}
	for {
		response, err := svc.GetGatewayResponses(context.TODO(), &apigateway.GetGatewayResponsesInput{
			RestApiId: restAPIID,
			Position:  position,
		})
		if err != nil {
			return err
		}
		if err := seen.check("GetGatewayResponses", response.Position, false); err != nil {
			return err
		}
		for _, response := range response.Items {
			if response.DefaultResponse {
				continue
			}
			responseTypeString := string(response.ResponseType)
			responseID := *restAPIID + "/" + responseTypeString
			g.Resources = append(g.Resources, terraformutils.NewResource(
				responseID,
				responseID,
				"aws_api_gateway_gateway_response",
				"aws",
				map[string]string{
					"rest_api_id":   *restAPIID,
					"response_type": responseTypeString,
				},
				apiGatewayAllowEmptyValues,
				map[string]interface{}{},
			))
		}
		position = response.Position
		if !awsHasMorePages(position) {
			break
		}
	}
	return nil
}

func (g *APIGatewayGenerator) loadDocumentationParts(svc *apigateway.Client, restAPIID *string) error {
	var position *string
	seen := awsPageTokens{}
	for {
		response, err := svc.GetDocumentationParts(context.TODO(), &apigateway.GetDocumentationPartsInput{
			RestApiId: restAPIID,
			Position:  position,
		})
		if err != nil {
			return err
		}
		if err := seen.check("GetDocumentationParts", response.Position, false); err != nil {
			return err
		}
		for _, documentationPart := range response.Items {
			documentationPartID := *restAPIID + "/" + *documentationPart.Id
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				documentationPartID,
				documentationPartID,
				"aws_api_gateway_documentation_part",
				"aws",
				apiGatewayAllowEmptyValues,
			))
		}
		position = response.Position
		if !awsHasMorePages(position) {
			break
		}
	}
	return nil
}

func (g *APIGatewayGenerator) loadDocumentationVersions(svc *apigateway.Client, restAPIID *string) error {
	var position *string
	seen := awsPageTokens{}
	for {
		response, err := svc.GetDocumentationVersions(context.TODO(), &apigateway.GetDocumentationVersionsInput{
			RestApiId: restAPIID,
			Position:  position,
		})
		if err != nil {
			return err
		}
		if err := seen.check("GetDocumentationVersions", response.Position, false); err != nil {
			return err
		}
		for _, documentationVersion := range response.Items {
			if resource, ok := newAPIGatewayDocumentationVersionResource(StringValue(restAPIID), documentationVersion); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
		position = response.Position
		if !awsHasMorePages(position) {
			break
		}
	}
	return nil
}

func (g *APIGatewayGenerator) loadAuthorizers(svc *apigateway.Client, restAPIID *string) error {
	var position *string
	seen := awsPageTokens{}
	for {
		response, err := svc.GetAuthorizers(context.TODO(), &apigateway.GetAuthorizersInput{
			RestApiId: restAPIID,
			Position:  position,
		})
		if err != nil {
			return err
		}
		if err := seen.check("GetAuthorizers", response.Position, false); err != nil {
			return err
		}
		for _, authorizer := range response.Items {
			authorizerID := StringValue(authorizer.Id)
			if authorizerID == "" {
				continue
			}
			// An unset identity source must override the provider's default.
			g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewSimpleResource(
				authorizerID,
				authorizerID,
				"aws_api_gateway_authorizer",
				"aws",
				append(slices.Clone(apiGatewayAllowEmptyValues), "^identity_source$"),
			), *restAPIID+apiGatewayResourceIDSeparator+authorizerID))
		}
		position = response.Position
		if !awsHasMorePages(position) {
			break
		}
	}
	return nil
}

func (g *APIGatewayGenerator) loadRequestValidators(svc *apigateway.Client, restAPIID *string) error {
	var position *string
	seen := awsPageTokens{}
	for {
		response, err := svc.GetRequestValidators(context.TODO(), &apigateway.GetRequestValidatorsInput{
			RestApiId: restAPIID,
			Position:  position,
		})
		if err != nil {
			return err
		}
		if err := seen.check("GetRequestValidators", response.Position, false); err != nil {
			return err
		}
		for _, validator := range response.Items {
			if resource, ok := newAPIGatewayRequestValidatorResource(StringValue(restAPIID), validator); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
		position = response.Position
		if !awsHasMorePages(position) {
			break
		}
	}
	return nil
}

func (g *APIGatewayGenerator) loadVpcLinks(svc *apigateway.Client) error {
	var links []apiGatewayNamed
	p := apigateway.NewGetVpcLinksPaginator(svc, &apigateway.GetVpcLinksInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetVpcLinks", page.Position, false); err != nil {
			return err
		}
		for _, vpcLink := range page.Items {
			links = append(links, apiGatewayNamed{StringValue(vpcLink.Id), StringValue(vpcLink.Name)})
		}
	}
	g.addNamed("aws_api_gateway_vpc_link", links, apiGatewayAllowEmptyValues)
	return nil
}

type apiGatewayNamed struct{ id, name string }

// Display names are optional and need not be unique. Keep the established
// address when they are; otherwise every resource sharing one needs its ID.
func (g *APIGatewayGenerator) addNamed(kind string, items []apiGatewayNamed, allowEmpty []string) {
	uses := make(map[string]int, len(items))
	for _, item := range items {
		uses[item.name]++
	}
	for _, item := range items {
		if item.id == "" {
			continue
		}
		name := item.name
		if name == "" {
			name = item.id
		} else if uses[name] > 1 {
			name += "_" + item.id
		}
		g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewSimpleResource(
			item.id, name, kind, "aws", allowEmpty,
		), item.id))
	}
}

func (g *APIGatewayGenerator) loadUsagePlans(svc *apigateway.Client) error {
	var plans []apiGatewayNamed
	p := apigateway.NewGetUsagePlansPaginator(svc, &apigateway.GetUsagePlansInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetUsagePlans", page.Position, false); err != nil {
			return err
		}
		for _, usagePlan := range page.Items {
			plans = append(plans, apiGatewayNamed{StringValue(usagePlan.Id), StringValue(usagePlan.Name)})
		}
	}
	if g.wants("api_gateway_usage_plan") {
		g.addNamed("aws_api_gateway_usage_plan", plans, apiGatewayAllowEmptyValues)
	}
	if !g.wants("api_gateway_usage_plan_key") {
		return nil
	}
	for _, plan := range plans {
		if !awsParentFilterAllows(g.Filter, "api_gateway_usage_plan_key", "usage_plan_id", plan.id) {
			continue
		}
		if err := g.loadUsagePlanKeys(svc, aws.String(plan.id)); err != nil && !apiGatewayResourceMissing(err) {
			return err
		}
	}
	return nil
}

func (g *APIGatewayGenerator) loadUsagePlanKeys(svc *apigateway.Client, usagePlanID *string) error {
	usagePlanIDValue := StringValue(usagePlanID)
	if usagePlanIDValue == "" {
		return nil
	}
	p := apigateway.NewGetUsagePlanKeysPaginator(svc, &apigateway.GetUsagePlanKeysInput{
		UsagePlanId: aws.String(usagePlanIDValue),
	})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetUsagePlanKeys", page.Position, false); err != nil {
			return err
		}
		for _, usagePlanKey := range page.Items {
			if resource, ok := newAPIGatewayUsagePlanKeyResource(usagePlanIDValue, usagePlanKey); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *APIGatewayGenerator) loadAPIKeys(svc *apigateway.Client) error {
	var keys []apiGatewayNamed
	p := apigateway.NewGetApiKeysPaginator(svc, &apigateway.GetApiKeysInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetApiKeys", page.Position, false); err != nil {
			return err
		}
		for _, apiKey := range page.Items {
			keys = append(keys, apiGatewayNamed{StringValue(apiKey.Id), StringValue(apiKey.Name)})
		}
	}
	// An empty description must override the provider's default text.
	g.addNamed("aws_api_gateway_api_key", keys, append(slices.Clone(apiGatewayAllowEmptyValues), "^description$"))
	return nil
}

func (g *APIGatewayGenerator) loadClientCertificates(svc *apigateway.Client) error {
	p := apigateway.NewGetClientCertificatesPaginator(svc, &apigateway.GetClientCertificatesInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetClientCertificates", page.Position, false); err != nil {
			return err
		}
		for _, certificate := range page.Items {
			if resource, ok := newAPIGatewayClientCertificateResource(certificate); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *APIGatewayGenerator) loadDomainBasePathMappings(svc *apigateway.Client) error {
	p := apigateway.NewGetDomainNamesPaginator(svc, &apigateway.GetDomainNamesInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetDomainNames", page.Position, false); err != nil {
			return err
		}
		for _, domainName := range page.Items {
			domainNameValue := StringValue(domainName.DomainName)
			if domainNameValue == "" {
				continue
			}
			if err := g.loadBasePathMappings(svc, domainNameValue, StringValue(domainName.DomainNameId)); err != nil && !apiGatewayResourceMissing(err) {
				return err
			}
		}
	}
	return nil
}

func (g *APIGatewayGenerator) loadBasePathMappings(svc *apigateway.Client, domainName, domainNameID string) error {
	input := &apigateway.GetBasePathMappingsInput{
		DomainName: aws.String(domainName),
	}
	if domainNameID != "" {
		input.DomainNameId = aws.String(domainNameID)
	}
	p := apigateway.NewGetBasePathMappingsPaginator(svc, input)
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("GetBasePathMappings", page.Position, false); err != nil {
			return err
		}
		for _, mapping := range page.Items {
			if g.shouldFilterBasePathMapping(mapping) {
				continue
			}
			if resource, ok := newAPIGatewayBasePathMappingResource(domainName, domainNameID, mapping); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func newAPIGatewayAccountResource(accountID string, output *apigateway.GetAccountOutput) (terraformutils.Resource, bool) {
	cloudwatchRoleARN := ""
	if output != nil {
		cloudwatchRoleARN = StringValue(output.CloudwatchRoleArn)
	}
	if accountID == "" || cloudwatchRoleARN == "" {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		apiGatewayAccountImportID(accountID),
		apiGatewayResourceName("account", accountID),
		apiGatewayAccountResourceType,
		"aws",
		map[string]string{
			"cloudwatch_role_arn": cloudwatchRoleARN,
		},
		apiGatewayAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newAPIGatewayBasePathMappingResource(domainName, domainNameID string, mapping types.BasePathMapping) (terraformutils.Resource, bool) {
	basePath := apiGatewayNormalizeBasePathMappingValue(StringValue(mapping.BasePath))
	if domainName == "" || StringValue(mapping.RestApiId) == "" || !apiGatewayBasePathMappingImportable(basePath) {
		return terraformutils.Resource{}, false
	}
	attributes := map[string]string{
		"api_id":      StringValue(mapping.RestApiId),
		"base_path":   basePath,
		"domain_name": domainName,
	}
	if domainNameID != "" {
		attributes["domain_name_id"] = domainNameID
	}
	if stageName := StringValue(mapping.Stage); stageName != "" {
		attributes["stage_name"] = stageName
	}
	return terraformutils.NewResource(
		apiGatewayBasePathMappingImportID(domainName, basePath, domainNameID),
		apiGatewayResourceName("base_path_mapping", domainName, basePath, domainNameID),
		apiGatewayBasePathMappingResourceType,
		"aws",
		attributes,
		apiGatewayAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newAPIGatewayClientCertificateResource(certificate types.ClientCertificate) (terraformutils.Resource, bool) {
	certificateID := StringValue(certificate.ClientCertificateId)
	if certificateID == "" {
		return terraformutils.Resource{}, false
	}
	attributes := map[string]string{}
	if description := StringValue(certificate.Description); description != "" {
		attributes["description"] = description
	}
	return terraformutils.NewResource(
		apiGatewayClientCertificateImportID(certificateID),
		apiGatewayResourceName("client_certificate", certificateID),
		apiGatewayClientCertificateResourceType,
		"aws",
		attributes,
		apiGatewayAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newAPIGatewayDocumentationVersionResource(restAPIID string, documentationVersion types.DocumentationVersion) (terraformutils.Resource, bool) {
	version := StringValue(documentationVersion.Version)
	if restAPIID == "" || version == "" {
		return terraformutils.Resource{}, false
	}
	attributes := map[string]string{
		"rest_api_id": restAPIID,
		"version":     version,
	}
	if description := StringValue(documentationVersion.Description); description != "" {
		attributes["description"] = description
	}
	return terraformutils.NewResource(
		apiGatewayDocumentationVersionImportID(restAPIID, version),
		apiGatewayResourceName("documentation_version", restAPIID, version),
		apiGatewayDocumentationVersionResourceType,
		"aws",
		attributes,
		apiGatewayAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newAPIGatewayRequestValidatorResource(restAPIID string, validator types.RequestValidator) (terraformutils.Resource, bool) {
	validatorID := StringValue(validator.Id)
	validatorName := StringValue(validator.Name)
	if restAPIID == "" || validatorID == "" || validatorName == "" {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		apiGatewayRequestValidatorStateID(validatorID),
		apiGatewayResourceName("request_validator", restAPIID, validatorID),
		apiGatewayRequestValidatorResourceType,
		"aws",
		map[string]string{
			"name":                        validatorName,
			"rest_api_id":                 restAPIID,
			"validate_request_body":       strconv.FormatBool(validator.ValidateRequestBody),
			"validate_request_parameters": strconv.FormatBool(validator.ValidateRequestParameters),
		},
		apiGatewayAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func newAPIGatewayResourceResource(restAPIID string, resource types.Resource) (terraformutils.Resource, bool) {
	resourceID := StringValue(resource.Id)
	parentID := StringValue(resource.ParentId)
	pathPart := StringValue(resource.PathPart)
	if restAPIID == "" || resourceID == "" || parentID == "" || pathPart == "" {
		return terraformutils.Resource{}, false
	}
	return awsImportFirst(terraformutils.NewResource(
		apiGatewayResourceStateID(resourceID),
		apiGatewayResourceName("resource", restAPIID, resourceID),
		apiGatewayResourceResourceType,
		"aws",
		map[string]string{
			"path":        StringValue(resource.Path),
			"path_part":   pathPart,
			"parent_id":   parentID,
			"rest_api_id": restAPIID,
		},
		apiGatewayAllowEmptyValues,
		map[string]interface{}{},
	), restAPIID+apiGatewayResourceIDSeparator+resourceID), true
}

func newAPIGatewayUsagePlanKeyResource(usagePlanID string, usagePlanKey types.UsagePlanKey) (terraformutils.Resource, bool) {
	keyID := StringValue(usagePlanKey.Id)
	keyType := StringValue(usagePlanKey.Type)
	if usagePlanID == "" || keyID == "" || keyType == "" {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		apiGatewayUsagePlanKeyStateID(keyID),
		apiGatewayResourceName("usage_plan_key", usagePlanID, keyID),
		apiGatewayUsagePlanKeyResourceType,
		"aws",
		map[string]string{
			"key_id":        keyID,
			"key_type":      keyType,
			"usage_plan_id": usagePlanID,
		},
		apiGatewayAllowEmptyValues,
		map[string]interface{}{},
	), true
}

func apiGatewayResourceMissing(err error) bool {
	var notFound *types.NotFoundException
	return errors.As(err, &notFound)
}

func (s *AWSService) dropAPIGatewayCredentials() {
	s.Resources = slices.DeleteFunc(s.Resources, func(r terraformutils.Resource) bool {
		exposed := apiGatewayExposesCredential(r)
		if exposed {
			s.CountSkipped(importreport.ReasonCredential, r.InstanceInfo.Type, r.InstanceState.ID)
		}
		return exposed
	})
}

// API Gateway returns variables and mapped parameters in plain text, and the
// provider stores them unmarked. Leave out resources holding a credential
// instead of publishing it, and name the field so the owner can move it.
func apiGatewayExposesCredential(r terraformutils.Resource) bool {
	var prefixes []string
	static := func(string) bool { return true }
	switch r.InstanceInfo.Type {
	case "aws_api_gateway_stage":
		prefixes = []string{"variables.", "canary_settings.0.stage_variable_overrides."}
	case "aws_apigatewayv2_stage":
		prefixes = []string{"stage_variables."}
	case "aws_api_gateway_integration":
		// REST mappings quote literals; anything else is an expression.
		prefixes, static = []string{"request_parameters."}, func(v string) bool { return strings.HasPrefix(v, "'") }
	case "aws_apigatewayv2_integration":
		prefixes, static = []string{"request_parameters."}, func(v string) bool { return !strings.Contains(v, "$") }
	default:
		return false
	}
	for key, value := range r.InstanceState.Attributes {
		for _, prefix := range prefixes {
			name, ok := strings.CutPrefix(key, prefix)
			if ok && name != "%" && static(value) && apiGatewayCredential(name, strings.Trim(value, "'")) {
				log.Printf("Skipping %s: %s%s looks like a credential", r.InstanceInfo.Id, prefix, name)
				return true
			}
		}
	}
	return false
}

var (
	apiGatewayCredentialName  = lazyregexp.New(`password|passwd|secret|token|credential|privatekey|accesskey|apikey|authorization`)
	apiGatewayReferenceName   = lazyregexp.New(`(arn|name|url|uri|id|ttl)$`)
	apiGatewayCredentialValue = lazyregexp.New(`^(AKIA|ASIA)[A-Z0-9]{16}$|^(?i:basic|bearer) \S|://[^/\s:@]+:[^/\s@]+@|-----BEGIN [A-Z ]*PRIVATE KEY`)
	apiGatewayNameSeparators  = strings.NewReplacer("_", "", "-", "", ".", "")
)

func apiGatewayCredential(name, value string) bool {
	if apiGatewayCredentialValue.MatchString(value) {
		return true
	}
	name = apiGatewayNameSeparators.Replace(strings.ToLower(name))
	return value != "" && !strings.HasPrefix(value, "arn:") &&
		apiGatewayCredentialName.MatchString(name) && !apiGatewayReferenceName.MatchString(name)
}

func apiGatewayAccountImportID(accountID string) string {
	return accountID
}

func apiGatewayAccountIDFromRoleARN(roleARN string) (string, bool) {
	parsedARN, err := arn.Parse(roleARN)
	if err != nil || !apiGatewayAWSAccountID(parsedARN.AccountID) {
		return "", false
	}
	return parsedARN.AccountID, true
}

func apiGatewayAWSAccountID(accountID string) bool {
	if len(accountID) != 12 {
		return false
	}
	for _, r := range accountID {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func apiGatewayBasePathMappingImportID(domainName, basePath, domainNameID string) string {
	parts := []string{domainName, basePath}
	if domainNameID != "" {
		parts = append(parts, domainNameID)
	}
	return strings.Join(parts, apiGatewayResourceIDSeparator)
}

func apiGatewayClientCertificateImportID(certificateID string) string {
	return certificateID
}

func apiGatewayDocumentationVersionImportID(restAPIID, version string) string {
	return strings.Join([]string{restAPIID, version}, apiGatewayResourceIDSeparator)
}

func apiGatewayRequestValidatorImportID(restAPIID, validatorID string) string {
	return strings.Join([]string{restAPIID, validatorID}, apiGatewayResourceIDSeparator)
}

// Terraformer seeds provider state directly before refresh. These IDs match the
// Terraform AWS provider read IDs after its importers parse composite import IDs
// and seed the required parent attributes.
func apiGatewayRequestValidatorStateID(validatorID string) string {
	return validatorID
}

func apiGatewayResourceStateID(resourceID string) string {
	return resourceID
}

func apiGatewayUsagePlanKeyImportID(usagePlanID, keyID string) string {
	return strings.Join([]string{usagePlanID, keyID}, apiGatewayResourceIDSeparator)
}

func apiGatewayUsagePlanKeyStateID(keyID string) string {
	return keyID
}

func apiGatewayNormalizeBasePathMappingValue(basePath string) string {
	if basePath == apiGatewayEmptyBasePathMappingValue {
		return ""
	}
	return basePath
}

func apiGatewayBasePathMappingImportable(basePath string) bool {
	return !strings.Contains(basePath, apiGatewayResourceIDSeparator)
}

func apiGatewayResourceName(parts ...string) string {
	var name strings.Builder
	for _, part := range parts {
		if part == "" {
			continue
		}
		if name.Len() > 0 {
			name.WriteString("_")
		}
		name.WriteString(strconv.Itoa(len(part)))
		name.WriteString("_")
		name.WriteString(part)
	}
	return name.String()
}
