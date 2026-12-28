// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
)

var lambdaAllowEmptyValues = []string{"tags."}

const (
	lambdaFunctionRecursionConfigResourceType = "aws_lambda_function_recursion_config"
	lambdaRuntimeManagementConfigResourceType = "aws_lambda_runtime_management_config"
)

type LambdaGenerator struct {
	AWSService
}

type lambdaFunctionReference struct {
	name  string
	arn   string
	image bool
}

func (g *LambdaGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	return g.discoverLambda((*lambdaSDKReader)(lambda.NewFromConfig(config)))
}

// A filter for another AWS service should not restrict this service. Global
// filters still need the full inventory for post-refresh attribute matching.
func (g *LambdaGenerator) wantsLambda(types ...string) bool {
	typed := false
	for _, filter := range g.Filter {
		name := normalizeAWSFilterServiceName(filter.ServiceName)
		if name == "" || slices.Contains(types, name) {
			return true
		}
		typed = typed || strings.HasPrefix(name, "lambda_")
	}
	return !typed
}

func (g *LambdaGenerator) discoverLambda(svc *lambdaSDKReader) error {
	// Only publish a complete inventory, including the last page of each child.
	discovery := &LambdaGenerator{AWSService: g.AWSService}
	discovery.Resources = nil
	if err := discovery.loadLambda(svc); err != nil {
		return err
	}
	g.Resources = discovery.Resources
	return nil
}

func (g *LambdaGenerator) loadLambda(svc *lambdaSDKReader) error {
	type functionChild struct {
		name string
		load func(*lambdaSDKReader, []lambdaFunctionReference) error
	}
	children := []functionChild{
		{"lambda_alias", g.addAliases},
		{"lambda_function_url", g.addFunctionURLs},
		{"lambda_provisioned_concurrency_config", g.addProvisionedConcurrencyConfigs},
		{"lambda_function_recursion_config", g.addFunctionRecursionConfigs},
		{"lambda_runtime_management_config", g.addRuntimeManagementConfigs},
	}
	children = slices.DeleteFunc(children, func(child functionChild) bool {
		return !g.wantsLambda(child.name)
	})
	if len(children) != 0 || g.wantsLambda("lambda_function", "lambda_permission", "lambda_function_event_invoke_config") {
		functions, err := g.addFunctions(svc)
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := child.load(svc, functions); err != nil {
				return fmt.Errorf("discovering %s: %w", child.name, err)
			}
		}
	}
	if g.wantsLambda("lambda_code_signing_config") {
		if err := g.addCodeSigningConfigs(svc); err != nil {
			return err
		}
	}
	if g.wantsLambda("lambda_event_source_mapping") {
		if err := g.addEventSourceMappings(svc); err != nil {
			return err
		}
	}
	if g.wantsLambda("lambda_layer_version", "lambda_layer_version_permission") {
		return g.addLayerVersions(svc)
	}
	return nil
}

func (g *LambdaGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	imagesOnly := g.lambdaImagesOnly()
	for i, r := range g.Resources {
		if imagesOnly && r.InstanceInfo.Type == "aws_lambda_function" {
			if err := validateLambdaImageState(r); err != nil {
				return err
			}
			delete(r.Item, "tags_all")
			continue
		}
		blocks, _ := r.Item["environment"].([]any)
		if len(blocks) == 0 {
			continue
		}
		environment, _ := blocks[0].(map[string]any)
		variables, _ := environment["variables"].(map[string]any)
		if len(variables) == 0 {
			// Lambda also returns an environment that has no variables.
			delete(g.Resources[i].Item, "environment")
		}
	}
	for i := range g.Resources {
		r := &g.Resources[i]
		switch r.InstanceInfo.Type {
		case "aws_lambda_function_event_invoke_config":
			if r.InstanceState.Attributes["maximum_event_age_in_seconds"] == "0" {
				delete(r.Item, "maximum_event_age_in_seconds")
			}
		case "aws_lambda_permission":
			// Read derives the conflicting prefix even for an explicit statement ID.
			delete(r.Item, "statement_id_prefix")
		case "aws_lambda_event_source_mapping":
			// SDK Read flattens absent stream options to zero, but the
			// schema rejects zero for these two optional/computed fields.
			for _, key := range []string{"maximum_record_age_in_seconds", "parallelization_factor"} {
				if r.InstanceState.Attributes[key] == "0" {
					delete(r.Item, key)
				}
			}
			delete(r.Item, "tags_all")
		case "aws_lambda_function_url", "aws_lambda_provisioned_concurrency_config":
		default:
			continue
		}
		if err := normalizeAWSResourceTimeouts(r); err != nil {
			return fmt.Errorf("normalize %s timeouts: %w", r.InstanceInfo.Type, err)
		}
	}
	return nil
}

// Match each child independently: a function selected for aliases need not
// allow reads of its URLs, runtime settings or other children.
func (g *LambdaGenerator) lambdaFunctionSelector(resourceType string) func(string) bool {
	names := awsTypedFilterValues(g.Filter, resourceType, "function_name")
	ids := awsTypedIDFilterValues(g.Filter, resourceType)
	parents := make(map[string]bool, len(ids))
	for id := range ids {
		var parent string
		switch resourceType {
		case "lambda_alias", "lambda_function_url":
			parent, _, _ = strings.Cut(id, "/")
		case "lambda_provisioned_concurrency_config":
			parent, _, _ = strings.Cut(id, ",")
		case "lambda_function_recursion_config":
			parent = id
		case "lambda_function_event_invoke_config":
			// The provider retains the full function ARN minus the qualifier.
			parent = id
			_, function, _ := strings.Cut(id, ":function:")
			if _, qualifier, ok := strings.Cut(function, ":"); ok {
				parent = strings.TrimSuffix(id, ":"+qualifier)
			}
		}
		parents[parent] = true
	}
	return func(function string) bool {
		return awsIDFilterAllows(names, function) && awsIDFilterAllows(parents, function)
	}
}

func (g *LambdaGenerator) addFunctions(svc *lambdaSDKReader) ([]lambdaFunctionReference, error) {
	var functions []lambdaFunctionReference
	emit := g.wantsLambda("lambda_function")
	imagesOnly := g.lambdaImagesOnly()
	permissions := g.wantsLambda("lambda_permission")
	invocations := g.wantsLambda("lambda_function_event_invoke_config")
	// Permission IDs identify statements, not their parent functions.
	permissionParents := awsTypedFilterValues(g.Filter, "lambda_permission", "function_name")
	permissionQualifiers := awsTypedFilterValues(g.Filter, "lambda_permission", "qualifier")
	invocationParent := g.lambdaFunctionSelector("lambda_function_event_invoke_config")
	p := lambda.NewListFunctionsPaginator(svc, &lambda.ListFunctionsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, err
		}
		if err := seen.check("ListFunctions", page.NextMarker, false); err != nil {
			return nil, err
		}
		for _, function := range page.Functions {
			arn := StringValue(function.FunctionArn)
			name := StringValue(function.FunctionName)
			if arn == "" || name == "" {
				continue
			}
			functions = append(functions, lambdaFunctionReference{name: name, arn: arn, image: function.PackageType == lambdatypes.PackageTypeImage})
			if imagesOnly {
				if function.PackageType == lambdatypes.PackageTypeImage && g.lambdaImageSelected(name, arn) {
					if err := g.addLambdaImage(svc, name, arn); err != nil {
						return nil, err
					}
				}
			} else if emit {
				g.Resources = append(g.Resources, terraformutils.NewResource(
					arn, name, "aws_lambda_function", "aws", map[string]string{"function_name": name},
					lambdaAllowEmptyValues, nil,
				))
			}
			if permissions && (awsIDFilterAllows(permissionParents, arn) || permissionParents[name]) {
				if err := g.addFunctionPermissions(svc, arn, name, permissionParents[name], permissionQualifiers); err != nil {
					return nil, err
				}
			}
			if invocations && invocationParent(arn) {
				if err := g.addEventInvokeConfigs(svc, name); err != nil {
					return nil, err
				}
			}
		}
	}
	return functions, nil
}

func (g *LambdaGenerator) addEventInvokeConfigs(svc *lambdaSDKReader, name string) error {
	p := lambda.NewListFunctionEventInvokeConfigsPaginator(svc, &lambda.ListFunctionEventInvokeConfigsInput{
		FunctionName: &name,
	})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			if lambdaResourceNotFound(err) {
				return nil
			}
			return err
		}
		if err := seen.check("ListFunctionEventInvokeConfigs", page.NextMarker, false); err != nil {
			return err
		}
		for _, config := range page.FunctionEventInvokeConfigs {
			// The provider parses the qualifier from the ID, not from the
			// parent function. Each alias/version has a separate configuration.
			id := StringValue(config.FunctionArn)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id, "feic_"+id, "aws_lambda_function_event_invoke_config", "aws", lambdaAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *LambdaGenerator) addAliases(svc *lambdaSDKReader, functions []lambdaFunctionReference) error {
	selected := g.lambdaFunctionSelector("lambda_alias")
	for _, function := range functions {
		if !selected(function.name) {
			continue
		}
		seen := awsPageTokens{}
		p := lambda.NewListAliasesPaginator(svc, &lambda.ListAliasesInput{
			FunctionName: &function.name,
		})
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if err != nil {
				if lambdaResourceNotFound(err) {
					break
				}
				return err
			}
			if err := seen.check("ListAliases", page.NextMarker, false); err != nil {
				return err
			}
			for _, alias := range page.Aliases {
				aliasName := StringValue(alias.Name)
				if aliasName == "" {
					continue
				}
				g.Resources = append(g.Resources, terraformutils.NewResource(
					lambdaAliasImportID(function.name, aliasName),
					lambdaResourceName(function.name, aliasName),
					"aws_lambda_alias",
					"aws",
					map[string]string{
						"function_name": function.name,
						"name":          aliasName,
					},
					lambdaAllowEmptyValues,
					map[string]interface{}{},
				))
			}
		}
	}
	return nil
}

func (g *LambdaGenerator) addFunctionURLs(svc *lambdaSDKReader, functions []lambdaFunctionReference) error {
	selected := g.lambdaFunctionSelector("lambda_function_url")
	for _, function := range functions {
		if !selected(function.name) {
			continue
		}
		seen := awsPageTokens{}
		p := lambda.NewListFunctionUrlConfigsPaginator(svc, &lambda.ListFunctionUrlConfigsInput{
			FunctionName: &function.name,
		})
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if err != nil {
				if lambdaResourceNotFound(err) {
					break
				}
				return err
			}
			if err := seen.check("ListFunctionUrlConfigs", page.NextMarker, false); err != nil {
				return err
			}
			for _, functionURL := range page.FunctionUrlConfigs {
				qualifier, ok := function.qualifier(StringValue(functionURL.FunctionArn))
				if !ok {
					continue
				}
				attributes := map[string]string{
					"function_name": function.name,
				}
				if qualifier != "" {
					attributes["qualifier"] = qualifier
				}
				g.Resources = append(g.Resources, terraformutils.NewResource(
					lambdaFunctionURLImportID(function.name, qualifier),
					lambdaResourceName(function.name, "url", qualifier),
					"aws_lambda_function_url",
					"aws",
					attributes,
					lambdaAllowEmptyValues,
					map[string]interface{}{},
				))
			}
		}
	}
	return nil
}

func (g *LambdaGenerator) addFunctionRecursionConfigs(svc *lambdaSDKReader, functions []lambdaFunctionReference) error {
	selected := g.lambdaFunctionSelector("lambda_function_recursion_config")
	for _, function := range functions {
		if !selected(function.name) {
			continue
		}
		config, err := svc.GetFunctionRecursionConfig(context.TODO(), &lambda.GetFunctionRecursionConfigInput{
			FunctionName: &function.name,
		})
		if err != nil {
			if lambdaResourceNotFound(err) {
				continue
			}
			return err
		}
		resource, ok := newLambdaFunctionRecursionConfigResource(function.name, config)
		if !ok {
			continue
		}
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func newLambdaFunctionRecursionConfigResource(functionName string, config *lambda.GetFunctionRecursionConfigOutput) (terraformutils.Resource, bool) {
	if functionName == "" || config == nil {
		return terraformutils.Resource{}, false
	}
	recursiveLoop := string(config.RecursiveLoop)
	if recursiveLoop == "" {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		lambdaFunctionRecursionConfigImportID(functionName),
		lambdaResourceNameWithLengths("function_recursion_config", functionName),
		lambdaFunctionRecursionConfigResourceType,
		"aws",
		map[string]string{
			"function_name":  functionName,
			"recursive_loop": recursiveLoop,
		},
		lambdaAllowEmptyValues,
		map[string]interface{}{},
	)
	setAwsFrameworkResourcePreserveIDAfterRefresh(&resource)
	return resource, true
}

func (g *LambdaGenerator) addRuntimeManagementConfigs(svc *lambdaSDKReader, functions []lambdaFunctionReference) error {
	const kind = "lambda_runtime_management_config"
	names := awsLookupValues(g.Filter, kind, "function_name")
	ids := awsLookupValues(g.Filter, kind, "id")
	qualifiers := awsLookupValues(g.Filter, kind, "qualifier")
	if (names != nil && len(names) == 0) || (qualifiers != nil && len(qualifiers) == 0) {
		return nil
	}
	versions := map[string][]string{}
	for id := range ids {
		name, qualifier, ok := strings.Cut(id, ",")
		if ok && awsIDFilterAllows(qualifiers, qualifier) {
			versions[name] = append(versions[name], qualifier)
		}
	}
	for _, function := range functions {
		// Image-based functions manage their own runtime.
		if function.image || !awsIDFilterAllows(names, function.name) {
			continue
		}
		// An exact ID already identifies the version. Do not require
		// ListVersionsByFunction or permission to read $LATEST as well.
		if ids != nil {
			for _, qualifier := range versions[function.name] {
				if qualifier == "$LATEST" {
					qualifier = ""
				} else if n, err := strconv.ParseUint(qualifier, 10, 64); err != nil || n == 0 {
					continue
				}
				if err := g.addRuntimeManagementConfig(svc, function.name, qualifier); err != nil {
					return err
				}
			}
			continue
		}
		if awsIDFilterAllows(qualifiers, "$LATEST") {
			if err := g.addRuntimeManagementConfig(svc, function.name, ""); err != nil {
				return err
			}
		}
		if len(qualifiers) == 1 && qualifiers["$LATEST"] {
			continue
		}

		seen := awsPageTokens{}
		p := lambda.NewListVersionsByFunctionPaginator(svc, &lambda.ListVersionsByFunctionInput{
			FunctionName: &function.name,
		})
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if err != nil {
				if lambdaResourceNotFound(err) {
					break
				}
				return err
			}
			if err := seen.check("ListVersionsByFunction", page.NextMarker, false); err != nil {
				return err
			}
			for _, version := range page.Versions {
				qualifier, ok := lambdaRuntimeManagementConfigQualifier(version)
				if !ok || !awsIDFilterAllows(qualifiers, qualifier) {
					continue
				}
				if err := g.addRuntimeManagementConfig(svc, function.name, qualifier); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (g *LambdaGenerator) addRuntimeManagementConfig(svc *lambdaSDKReader, functionName, qualifier string) error {
	input := &lambda.GetRuntimeManagementConfigInput{
		FunctionName: &functionName,
	}
	if qualifier != "" {
		input.Qualifier = &qualifier
	}
	config, err := svc.GetRuntimeManagementConfig(context.TODO(), input)
	if err != nil {
		if lambdaResourceNotFound(err) {
			return nil
		}
		return err
	}
	resource, ok := newLambdaRuntimeManagementConfigResource(functionName, qualifier, config)
	if !ok {
		return nil
	}
	g.Resources = append(g.Resources, resource)
	return nil
}

func lambdaRuntimeManagementConfigQualifier(version lambdatypes.FunctionConfiguration) (string, bool) {
	qualifier := StringValue(version.Version)
	if qualifier == "" || qualifier == "$LATEST" {
		return "", false
	}
	return qualifier, true
}

func newLambdaRuntimeManagementConfigResource(functionName, qualifier string, config *lambda.GetRuntimeManagementConfigOutput) (terraformutils.Resource, bool) {
	if functionName == "" || config == nil {
		return terraformutils.Resource{}, false
	}
	stateQualifier := lambdaRuntimeManagementConfigStateQualifier(qualifier)
	attributes := map[string]string{
		"function_name": functionName,
		"qualifier":     stateQualifier,
	}
	if runtimeVersionARN := StringValue(config.RuntimeVersionArn); runtimeVersionARN != "" {
		attributes["runtime_version_arn"] = runtimeVersionARN
	}
	if updateRuntimeOn := string(config.UpdateRuntimeOn); updateRuntimeOn != "" {
		attributes["update_runtime_on"] = updateRuntimeOn
	}
	resource := terraformutils.NewResource(
		lambdaRuntimeManagementConfigImportID(functionName, stateQualifier),
		lambdaResourceNameWithLengths("runtime_management_config", functionName, qualifier),
		lambdaRuntimeManagementConfigResourceType,
		"aws",
		attributes,
		lambdaAllowEmptyValues,
		map[string]interface{}{},
	)
	setAwsFrameworkResourcePreserveIDAfterRefresh(&resource)
	return resource, true
}

func (g *LambdaGenerator) addProvisionedConcurrencyConfigs(svc *lambdaSDKReader, functions []lambdaFunctionReference) error {
	selected := g.lambdaFunctionSelector("lambda_provisioned_concurrency_config")
	for _, function := range functions {
		if !selected(function.name) {
			continue
		}
		seen := awsPageTokens{}
		p := lambda.NewListProvisionedConcurrencyConfigsPaginator(svc, &lambda.ListProvisionedConcurrencyConfigsInput{
			FunctionName: &function.name,
		})
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if err != nil {
				if lambdaResourceNotFound(err) {
					break
				}
				return err
			}
			if err := seen.check("ListProvisionedConcurrencyConfigs", page.NextMarker, false); err != nil {
				return err
			}
			for _, config := range page.ProvisionedConcurrencyConfigs {
				qualifier, ok := function.qualifier(StringValue(config.FunctionArn))
				g.countUnready(!ok || qualifier == "" || config.Status == lambdatypes.ProvisionedConcurrencyStatusEnumReady, "aws_lambda_provisioned_concurrency_config", lambdaProvisionedConcurrencyConfigImportID(function.name, qualifier), awsStateReason(string(config.Status)))
				if !ok || qualifier == "" || config.Status != lambdatypes.ProvisionedConcurrencyStatusEnumReady ||
					aws.ToInt32(config.AllocatedProvisionedConcurrentExecutions) <= 0 {
					continue
				}
				g.Resources = append(g.Resources, terraformutils.NewResource(
					lambdaProvisionedConcurrencyConfigImportID(function.name, qualifier),
					lambdaResourceName(function.name, "provisioned_concurrency", qualifier),
					"aws_lambda_provisioned_concurrency_config",
					"aws",
					map[string]string{
						"function_name":                     function.name,
						"qualifier":                         qualifier,
						"provisioned_concurrent_executions": strconv.FormatInt(int64(aws.ToInt32(config.AllocatedProvisionedConcurrentExecutions)), 10),
					},
					lambdaAllowEmptyValues,
					map[string]interface{}{},
				))
			}
		}
	}
	return nil
}

func (g *LambdaGenerator) addCodeSigningConfigs(svc *lambdaSDKReader) error {
	p := lambda.NewListCodeSigningConfigsPaginator(svc, &lambda.ListCodeSigningConfigsInput{})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListCodeSigningConfigs", page.NextMarker, false); err != nil {
			return err
		}
		for _, config := range page.CodeSigningConfigs {
			configARN := StringValue(config.CodeSigningConfigArn)
			if configARN == "" {
				continue
			}
			resourceName := StringValue(config.CodeSigningConfigId)
			if resourceName == "" {
				resourceName = configARN
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				configARN,
				lambdaResourceName("code_signing", resourceName),
				"aws_lambda_code_signing_config",
				"aws",
				lambdaAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *LambdaGenerator) addEventSourceMappings(svc *lambdaSDKReader) error {
	input := &lambda.ListEventSourceMappingsInput{}
	if names := awsTypedFilterValues(g.Filter, "lambda_event_source_mapping", "function_name"); len(names) == 1 {
		for name := range names {
			input.FunctionName = &name
		}
	}
	if sources := awsTypedFilterValues(g.Filter, "lambda_event_source_mapping", "event_source_arn"); len(sources) == 1 {
		for source := range sources {
			input.EventSourceArn = &source
		}
	}
	p := lambda.NewListEventSourceMappingsPaginator(svc, input)
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListEventSourceMappings", page.NextMarker, false); err != nil {
			return err
		}
		for _, mapping := range page.EventSourceMappings {
			mappingUUID := StringValue(mapping.UUID)
			eventSourceARN := StringValue(mapping.EventSourceArn)
			functionARN := StringValue(mapping.FunctionArn)
			state := StringValue(mapping.State)
			g.countUnready(functionARN == "" || state == "Enabled" || state == "Disabled", "aws_lambda_event_source_mapping", mappingUUID, awsStateReason(state))
			if mappingUUID == "" || functionARN == "" || (state != "Enabled" && state != "Disabled") ||
				(eventSourceARN == "") == (mapping.SelfManagedEventSource == nil) {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewResource(
				mappingUUID,
				mappingUUID,
				"aws_lambda_event_source_mapping",
				"aws",
				lambdaEventSourceMappingAttributes(functionARN, eventSourceARN),
				lambdaAllowEmptyValues,
				map[string]interface{}{},
			))
		}
	}
	return nil
}

func lambdaEventSourceMappingAttributes(functionARN, eventSourceARN string) map[string]string {
	attributes := map[string]string{
		"function_name": functionARN,
	}
	if eventSourceARN != "" {
		attributes["event_source_arn"] = eventSourceARN
	}
	return attributes
}

func lambdaAliasImportID(functionName, aliasName string) string {
	return functionName + "/" + aliasName
}

func lambdaFunctionURLImportID(functionName, qualifier string) string {
	if qualifier == "" {
		return functionName
	}
	return functionName + "/" + qualifier
}

func lambdaProvisionedConcurrencyConfigImportID(functionName, qualifier string) string {
	return functionName + "," + qualifier
}

func lambdaFunctionRecursionConfigImportID(functionName string) string {
	return functionName
}

func lambdaRuntimeManagementConfigImportID(functionName, qualifier string) string {
	return functionName + "," + lambdaRuntimeManagementConfigStateQualifier(qualifier)
}

func lambdaRuntimeManagementConfigStateQualifier(qualifier string) string {
	if qualifier == "" {
		return "$LATEST"
	}
	return qualifier
}

func (f lambdaFunctionReference) qualifier(arn string) (string, bool) {
	if arn == f.arn {
		return "", true
	}
	qualifier, ok := strings.CutPrefix(arn, f.arn+":")
	return qualifier, ok && qualifier != "" && !strings.Contains(qualifier, ":")
}

func lambdaResourceName(parts ...string) string {
	var name string
	for _, part := range parts {
		if part == "" {
			continue
		}
		if name != "" {
			name += "_"
		}
		name += part
	}
	return name
}

func lambdaResourceNameWithLengths(parts ...string) string {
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

func lambdaResourceNotFound(err error) bool {
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == "ResourceNotFoundException"
}

func (g *LambdaGenerator) addLayerVersions(svc *lambdaSDKReader) error {
	p := lambda.NewListLayersPaginator(svc, &lambda.ListLayersInput{})
	seen := awsPageTokens{}
	emit := g.wantsLambda("lambda_layer_version")
	permissions := g.wantsLambda("lambda_layer_version_permission")
	ids := awsTypedIDFilterValues(g.Filter, "lambda_layer_version_permission")
	names := awsTypedFilterValues(g.Filter, "lambda_layer_version_permission", "layer_name")
	parents := make(map[string]bool, len(ids))
	for id := range ids {
		name, _, _ := strings.Cut(id, ",")
		parents[name] = true
	}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListLayers", page.NextMarker, false); err != nil {
			return err
		}
		for _, layer := range page.Layers {
			name := StringValue(layer.LayerName)
			if name == "" {
				continue
			}
			loadPolicy := permissions && awsIDFilterAllows(names, name) && awsIDFilterAllows(parents, name)
			if emit || loadPolicy {
				if err := g.addLayerVersionsForName(svc, name, emit, loadPolicy, ids); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (g *LambdaGenerator) addLayerVersionsForName(svc *lambdaSDKReader, name string, emit, permissions bool, ids map[string]bool) error {
	p := lambda.NewListLayerVersionsPaginator(svc, &lambda.ListLayerVersionsInput{LayerName: &name})
	seen := awsPageTokens{}
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			if lambdaResourceNotFound(err) {
				return nil
			}
			return err
		}
		if err := seen.check("ListLayerVersions", page.NextMarker, false); err != nil {
			return err
		}
		for _, version := range page.LayerVersions {
			arn := StringValue(version.LayerVersionArn)
			if arn == "" || version.Version <= 0 {
				continue
			}
			if emit {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					arn, arn, "aws_lambda_layer_version", "aws", lambdaAllowEmptyValues,
				))
			}
			if permissions && (len(ids) == 0 || ids[lambdaLayerPermissionID(name, version.Version)]) {
				if err := g.addLayerPermission(svc, name, version); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
