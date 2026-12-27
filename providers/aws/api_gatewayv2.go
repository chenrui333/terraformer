// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var (
	apiGatewayV2AllowEmptyValues = []string{"tags."}

	apiGatewayV2APITypes = []string{
		"apigatewayv2_api", "apigatewayv2_stage", "apigatewayv2_model",
		"apigatewayv2_route", "apigatewayv2_route_response",
		"apigatewayv2_integration", "apigatewayv2_integration_response",
		"apigatewayv2_deployment", "apigatewayv2_authorizer",
	}
)

type APIGatewayV2Generator struct {
	AWSService
}

func (g *APIGatewayV2Generator) InitResources() error {
	config, err := g.generateConfig()
	if err != nil {
		return err
	}
	return g.discover(apigatewayv2.NewFromConfig(config))
}

func (g *APIGatewayV2Generator) discover(svc *apigatewayv2.Client) error {
	for _, loader := range []struct {
		types []string
		load  func(*apigatewayv2.Client) error
	}{
		{apiGatewayV2APITypes, g.loadRestApis},
		{[]string{"apigatewayv2_vpc_link"}, g.loadVpcLinks},
		{[]string{"apigatewayv2_domain_name", "apigatewayv2_api_mapping"}, g.loadDomainNames},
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

func (g *APIGatewayV2Generator) wants(types ...string) bool {
	return awsWantsTypes(g.Filter, "apigatewayv2_", types...)
}

func (g *APIGatewayV2Generator) wantsChild(apiID string, types ...string) bool {
	return slices.ContainsFunc(types, func(kind string) bool {
		return g.wants(kind) && awsParentFilterAllows(g.Filter, kind, "api_id", apiID)
	})
}

// After refresh a stage is identified by its name alone, so "prod" in two
// APIs must not be treated as one resource.
func (g *APIGatewayV2Generator) InitialCleanup() {
	g.Resources = awsFilterResources(g.Filter, g.Resources, true)
}

func (g *APIGatewayV2Generator) PostRefreshCleanup() {
	g.Resources = awsFilterResources(g.Filter, g.Resources, false)
}

func (g *APIGatewayV2Generator) PostConvertHook() error {
	g.dropAPIGatewayCredentials()
	for i := range g.Resources {
		r := &g.Resources[i]
		switch r.InstanceInfo.Type {
		case "aws_apigatewayv2_stage":
			// API Gateway replaces the deployment of these stages on every
			// change and rejects an explicit one.
			if r.InstanceState.Attributes["auto_deploy"] == "true" {
				delete(r.Item, "deployment_id")
			}
		case "aws_apigatewayv2_authorizer", "aws_apigatewayv2_domain_name":
			if err := normalizeAWSResourceTimeouts(r); err != nil {
				return err
			}
		}
	}
	// Selection expressions and URIs use ${...} for their own variables.
	terraformutils.EscapeResourceLiterals(g.Resources)
	removeComputedTags(g.Resources)
	return nil
}

func (g *APIGatewayV2Generator) loadRestApis(svc *apigatewayv2.Client) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetApisInput{}
	for {
		output, err := svc.GetApis(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetApis", output.NextToken, false); err != nil {
			return err
		}
		if err := g.processRestApis(svc, output.Items); err != nil {
			return err
		}
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processRestApis(svc *apigatewayv2.Client, output []types.Api) error {
	children := []struct {
		types     []string
		load      func(*apigatewayv2.Client, string, bool) error
		websocket bool // the API type supports these children
	}{
		{types: []string{"apigatewayv2_stage"}, load: g.loadStages},
		{types: []string{"apigatewayv2_model"}, load: g.loadModels, websocket: true},
		{types: []string{"apigatewayv2_route", "apigatewayv2_route_response"}, load: g.loadRoutes},
		{types: []string{"apigatewayv2_integration", "apigatewayv2_integration_response"}, load: g.loadIntegrations},
		{types: []string{"apigatewayv2_deployment"}, load: g.loadDeployments},
		{types: []string{"apigatewayv2_authorizer"}, load: g.loadAuthorizers},
	}
	for _, restAPI := range output {
		apiID := StringValue(restAPI.ApiId)
		if apiID == "" {
			continue
		}
		if g.wants("apigatewayv2_api") {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				apiID,
				apiGatewayV2ResourceName(apiID, StringValue(restAPI.Name)),
				"aws_apigatewayv2_api",
				"aws",
				apiGatewayV2AllowEmptyValues,
			))
		}
		websocket := restAPI.ProtocolType == types.ProtocolTypeWebsocket
		for _, child := range children {
			if (child.websocket && !websocket) || !g.wantsChild(apiID, child.types...) {
				continue
			}
			if err := child.load(svc, apiID, websocket); err != nil && !apiGatewayV2ResourceMissing(err) {
				return err
			}
		}
	}
	return nil
}

func (g *APIGatewayV2Generator) loadStages(svc *apigatewayv2.Client, apiID string, _ bool) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetStagesInput{
		ApiId: aws.String(apiID),
	}
	for {
		output, err := svc.GetStages(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetStages", output.NextToken, false); err != nil {
			return err
		}
		g.processStages(output.Items, apiID)
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processStages(output []types.Stage, apiID string) {
	for _, stage := range output {
		if apiGatewayV2Managed(stage.ApiGatewayManaged) {
			g.countKept(importreport.ReasonProviderManaged, "apigatewayv2_stage", apiGatewayV2ImportID(apiID, StringValue(stage.StageName)))
			continue
		}
		stageName := StringValue(stage.StageName)
		if stageName == "" {
			continue
		}
		stageID := apiGatewayV2ImportID(apiID, stageName)
		g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewResource(
			stageID,
			stageID,
			"aws_apigatewayv2_stage",
			"aws",
			map[string]string{
				"api_id": apiID,
				"name":   stageName,
			},
			apiGatewayV2AllowEmptyValues,
			map[string]interface{}{},
		), stageID))
	}
}

func (g *APIGatewayV2Generator) loadModels(svc *apigatewayv2.Client, apiID string, _ bool) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetModelsInput{
		ApiId: aws.String(apiID),
	}
	for {
		output, err := svc.GetModels(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetModels", output.NextToken, false); err != nil {
			return err
		}
		g.processModels(output.Items, apiID)
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processModels(output []types.Model, apiID string) {
	for _, model := range output {
		modelID := StringValue(model.ModelId)
		if modelID == "" {
			continue
		}
		g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewResource(
			apiGatewayV2ImportID(apiID, modelID),
			apiGatewayV2ResourceName(apiID, modelID),
			"aws_apigatewayv2_model",
			"aws",
			map[string]string{
				"api_id":       apiID,
				"content_type": StringValue(model.ContentType),
				"name":         StringValue(model.Name),
				"schema":       StringValue(model.Schema),
			},
			apiGatewayV2AllowEmptyValues,
			map[string]interface{}{},
		), apiGatewayV2ImportID(apiID, modelID)))
	}
}

func (g *APIGatewayV2Generator) loadRoutes(svc *apigatewayv2.Client, apiID string, websocket bool) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetRoutesInput{
		ApiId: aws.String(apiID),
	}
	for {
		output, err := svc.GetRoutes(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetRoutes", output.NextToken, false); err != nil {
			return err
		}
		if err := g.processRoutes(svc, output.Items, apiID, websocket); err != nil {
			return err
		}
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processRoutes(svc *apigatewayv2.Client, output []types.Route, apiID string, websocket bool) error {
	emit := g.wantsChild(apiID, "apigatewayv2_route")
	// HTTP APIs have no route or integration responses.
	responses := websocket && g.wantsChild(apiID, "apigatewayv2_route_response")
	for _, route := range output {
		if apiGatewayV2Managed(route.ApiGatewayManaged) {
			g.countKept(importreport.ReasonProviderManaged, "apigatewayv2_route", apiGatewayV2ImportID(apiID, StringValue(route.RouteId)))
			continue
		}
		routeID := StringValue(route.RouteId)
		if routeID == "" {
			continue
		}
		if emit {
			g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewResource(
				apiGatewayV2ImportID(apiID, routeID),
				apiGatewayV2ResourceName(apiID, routeID),
				"aws_apigatewayv2_route",
				"aws",
				map[string]string{
					"api_id":    apiID,
					"route_key": StringValue(route.RouteKey),
					"target":    StringValue(route.Target),
				},
				apiGatewayV2AllowEmptyValues,
				map[string]interface{}{},
			), apiGatewayV2ImportID(apiID, routeID)))
		}
		if !responses {
			continue
		}
		if err := g.loadRouteResponses(svc, apiID, routeID); err != nil && !apiGatewayV2ResourceMissing(err) {
			return err
		}
	}
	return nil
}

func (g *APIGatewayV2Generator) loadRouteResponses(svc *apigatewayv2.Client, apiID string, routeID string) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetRouteResponsesInput{
		ApiId:   aws.String(apiID),
		RouteId: aws.String(routeID),
	}
	for {
		output, err := svc.GetRouteResponses(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetRouteResponses", output.NextToken, false); err != nil {
			return err
		}
		g.processRouteResponses(output.Items, apiID, routeID)
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processRouteResponses(output []types.RouteResponse, apiID string, routeID string) {
	for _, response := range output {
		responseID := StringValue(response.RouteResponseId)
		if responseID == "" {
			continue
		}
		g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewResource(
			apiGatewayV2ImportID(apiID, routeID, responseID),
			apiGatewayV2ResourceName(apiID, routeID, responseID),
			"aws_apigatewayv2_route_response",
			"aws",
			map[string]string{
				"api_id":             apiID,
				"route_id":           routeID,
				"route_response_key": StringValue(response.RouteResponseKey),
			},
			apiGatewayV2AllowEmptyValues,
			map[string]interface{}{},
		), apiGatewayV2ImportID(apiID, routeID, responseID)))
	}
}

func (g *APIGatewayV2Generator) loadIntegrations(svc *apigatewayv2.Client, apiID string, websocket bool) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetIntegrationsInput{
		ApiId: aws.String(apiID),
	}
	for {
		output, err := svc.GetIntegrations(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetIntegrations", output.NextToken, false); err != nil {
			return err
		}
		if err := g.processIntegrations(svc, output.Items, apiID, websocket); err != nil {
			return err
		}
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processIntegrations(svc *apigatewayv2.Client, output []types.Integration, apiID string, websocket bool) error {
	emit := g.wantsChild(apiID, "apigatewayv2_integration")
	responses := websocket && g.wantsChild(apiID, "apigatewayv2_integration_response")
	for _, integration := range output {
		if apiGatewayV2Managed(integration.ApiGatewayManaged) {
			g.countKept(importreport.ReasonProviderManaged, "apigatewayv2_integration", apiGatewayV2ImportID(apiID, StringValue(integration.IntegrationId)))
			continue
		}
		integrationID := StringValue(integration.IntegrationId)
		if integrationID == "" {
			continue
		}
		if emit {
			g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewResource(
				apiGatewayV2ImportID(apiID, integrationID),
				apiGatewayV2ResourceName(apiID, integrationID),
				"aws_apigatewayv2_integration",
				"aws",
				map[string]string{
					"api_id":             apiID,
					"integration_method": StringValue(integration.IntegrationMethod),
					"integration_type":   string(integration.IntegrationType),
					"integration_uri":    StringValue(integration.IntegrationUri),
				},
				apiGatewayV2AllowEmptyValues,
				map[string]interface{}{},
			), apiGatewayV2ImportID(apiID, integrationID)))
		}
		if !responses {
			continue
		}
		if err := g.loadIntegrationResponses(svc, apiID, integrationID); err != nil && !apiGatewayV2ResourceMissing(err) {
			return err
		}
	}
	return nil
}

func (g *APIGatewayV2Generator) loadIntegrationResponses(svc *apigatewayv2.Client, apiID string, integrationID string) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetIntegrationResponsesInput{
		ApiId:         aws.String(apiID),
		IntegrationId: aws.String(integrationID),
	}
	for {
		output, err := svc.GetIntegrationResponses(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetIntegrationResponses", output.NextToken, false); err != nil {
			return err
		}
		g.processIntegrationResponses(output.Items, apiID, integrationID)
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processIntegrationResponses(output []types.IntegrationResponse, apiID string, integrationID string) {
	for _, response := range output {
		responseID := StringValue(response.IntegrationResponseId)
		if responseID == "" {
			continue
		}
		g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewResource(
			apiGatewayV2ImportID(apiID, integrationID, responseID),
			apiGatewayV2ResourceName(apiID, integrationID, responseID),
			"aws_apigatewayv2_integration_response",
			"aws",
			map[string]string{
				"api_id":                   apiID,
				"integration_id":           integrationID,
				"integration_response_key": StringValue(response.IntegrationResponseKey),
			},
			apiGatewayV2AllowEmptyValues,
			map[string]interface{}{},
		), apiGatewayV2ImportID(apiID, integrationID, responseID)))
	}
}

func (g *APIGatewayV2Generator) loadDeployments(svc *apigatewayv2.Client, apiID string, _ bool) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetDeploymentsInput{
		ApiId: aws.String(apiID),
	}
	for {
		output, err := svc.GetDeployments(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetDeployments", output.NextToken, false); err != nil {
			return err
		}
		g.processDeployments(output.Items, apiID)
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processDeployments(output []types.Deployment, apiID string) {
	for _, deployment := range output {
		deploymentID := StringValue(deployment.DeploymentId)
		// API Gateway creates and retires the deployments of auto-deploy stages.
		if deploymentID == "" || aws.ToBool(deployment.AutoDeployed) {
			continue
		}
		g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewResource(
			apiGatewayV2ImportID(apiID, deploymentID),
			apiGatewayV2ResourceName(apiID, deploymentID),
			"aws_apigatewayv2_deployment",
			"aws",
			map[string]string{
				"api_id": apiID,
			},
			apiGatewayV2AllowEmptyValues,
			map[string]interface{}{},
		), apiGatewayV2ImportID(apiID, deploymentID)))
	}
}

func (g *APIGatewayV2Generator) loadAuthorizers(svc *apigatewayv2.Client, apiID string, _ bool) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetAuthorizersInput{
		ApiId: aws.String(apiID),
	}
	for {
		output, err := svc.GetAuthorizers(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetAuthorizers", output.NextToken, false); err != nil {
			return err
		}
		g.processAuthorizers(output.Items, apiID)
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processAuthorizers(output []types.Authorizer, apiID string) {
	for _, authorizer := range output {
		authorizerID := StringValue(authorizer.AuthorizerId)
		if authorizerID == "" {
			continue
		}
		g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewResource(
			apiGatewayV2ImportID(apiID, authorizerID),
			apiGatewayV2ResourceName(apiID, authorizerID),
			"aws_apigatewayv2_authorizer",
			"aws",
			map[string]string{
				"api_id":          apiID,
				"authorizer_type": string(authorizer.AuthorizerType),
				"name":            StringValue(authorizer.Name),
			},
			apiGatewayV2AllowEmptyValues,
			map[string]interface{}{},
		), apiGatewayV2ImportID(apiID, authorizerID)))
	}
}

func (g *APIGatewayV2Generator) loadVpcLinks(svc *apigatewayv2.Client) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetVpcLinksInput{}
	for {
		output, err := svc.GetVpcLinks(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetVpcLinks", output.NextToken, false); err != nil {
			return err
		}
		g.processVpcLinks(output.Items)
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processVpcLinks(output []types.VpcLink) {
	for _, vpcLink := range output {
		vpcLinkID := StringValue(vpcLink.VpcLinkId)
		if vpcLinkID == "" {
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			vpcLinkID,
			vpcLinkID,
			"aws_apigatewayv2_vpc_link",
			"aws",
			apiGatewayV2AllowEmptyValues,
		))
	}
}

func (g *APIGatewayV2Generator) loadDomainNames(svc *apigatewayv2.Client) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetDomainNamesInput{}
	for {
		output, err := svc.GetDomainNames(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetDomainNames", output.NextToken, false); err != nil {
			return err
		}
		if err := g.processDomainNames(svc, output.Items); err != nil {
			return err
		}
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processDomainNames(svc *apigatewayv2.Client, output []types.DomainName) error {
	emit, mappings := g.wants("apigatewayv2_domain_name"), g.wants("apigatewayv2_api_mapping")
	for _, domainName := range output {
		domain := StringValue(domainName.DomainName)
		if domain == "" {
			continue
		}
		if emit {
			g.Resources = append(g.Resources, terraformutils.NewResource(
				domain,
				domain,
				"aws_apigatewayv2_domain_name",
				"aws",
				map[string]string{
					"domain_name": domain,
				},
				apiGatewayV2AllowEmptyValues,
				map[string]interface{}{},
			))
		}
		if !mappings {
			continue
		}
		if err := g.loadAPIMappings(svc, domain); err != nil && !apiGatewayV2ResourceMissing(err) {
			return err
		}
	}
	return nil
}

func (g *APIGatewayV2Generator) loadAPIMappings(svc *apigatewayv2.Client, domainName string) error {
	seen := awsPageTokens{}
	input := &apigatewayv2.GetApiMappingsInput{
		DomainName: aws.String(domainName),
	}
	for {
		output, err := svc.GetApiMappings(context.TODO(), input)
		if err != nil {
			return err
		}
		if err := seen.check("GetApiMappings", output.NextToken, false); err != nil {
			return err
		}
		g.processAPIMappings(output.Items, domainName)
		if !awsHasMorePages(output.NextToken) {
			return nil
		}
		input.NextToken = output.NextToken
	}
}

func (g *APIGatewayV2Generator) processAPIMappings(output []types.ApiMapping, domainName string) {
	for _, mapping := range output {
		mappingID := StringValue(mapping.ApiMappingId)
		if mappingID == "" {
			continue
		}
		g.Resources = append(g.Resources, awsImportFirst(terraformutils.NewResource(
			apiGatewayV2ImportID(mappingID, domainName),
			apiGatewayV2ResourceName(domainName, mappingID),
			"aws_apigatewayv2_api_mapping",
			"aws",
			map[string]string{
				"api_id":          StringValue(mapping.ApiId),
				"api_mapping_key": StringValue(mapping.ApiMappingKey),
				"domain_name":     domainName,
				"stage":           StringValue(mapping.Stage),
			},
			apiGatewayV2AllowEmptyValues,
			map[string]interface{}{},
		), apiGatewayV2ImportID(mappingID, domainName)))
	}
}

func apiGatewayV2ImportID(parts ...string) string {
	return strings.Join(parts, "/")
}

func apiGatewayV2ResourceName(parts ...string) string {
	filtered := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			filtered = append(filtered, part)
		}
	}
	return strings.Join(filtered, "/")
}

func apiGatewayV2Managed(managed *bool) bool {
	return managed != nil && *managed
}

func apiGatewayV2ResourceMissing(err error) bool {
	var notFound *types.NotFoundException
	return errors.As(err, &notFound)
}
