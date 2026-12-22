// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

// Keep broad and mixed package imports backward compatible. Only an explicit
// Image selector opts in to the stricter source and environment checks.
func (g *LambdaGenerator) lambdaImagesOnly() bool {
	for _, f := range g.Filter {
		if f.ServiceName == "lambda_function" && f.FieldPath == "package_type" &&
			len(f.AcceptableValues) == 1 && f.AcceptableValues[0] == string(lambdatypes.PackageTypeImage) {
			return true
		}
	}
	return false
}

func (g *LambdaGenerator) lambdaImageSelected(name, arn string) bool {
	// Filters are ANDed across clauses, including global selectors. A union
	// here can make an excluded function's denied GetFunction abort the import.
	for _, f := range g.Filter {
		if !f.IsApplicable("lambda_function") || len(f.AcceptableValues) == 0 {
			continue
		}
		var value string
		switch f.FieldPath {
		case "id", "arn":
			value = arn
		case "function_name":
			value = name
		case "package_type":
			value = string(lambdatypes.PackageTypeImage)
		default:
			continue
		}
		if !slices.Contains(f.AcceptableValues, value) {
			return false
		}
	}
	return true
}

// Idle and deactivated functions keep their configuration, and waiting does not
// make them active again.
func lambdaStateSettled(state lambdatypes.State) bool {
	switch state {
	case lambdatypes.StateActive, lambdatypes.StateActiveNonInvocable, lambdatypes.StateInactive, lambdatypes.StateDeactivated:
		return true
	}
	return false
}

func lambdaImageGuidance(name, reason string) error {
	return importreport.Guidance(fmt.Sprintf("Lambda image function %q: %s", name, reason))
}

func (g *LambdaGenerator) addLambdaImage(svc *lambdaSDKReader, name, arn string) error {
	// ListFunctions does not include the authored image URI or lifecycle
	// status. GetFunction can also return a successful but incomplete result.
	output, err := svc.GetFunction(context.TODO(), &lambda.GetFunctionInput{FunctionName: &arn})
	if err != nil {
		return fmt.Errorf("reading Lambda image function %s: %w", name, err)
	}
	config := output.Configuration
	switch {
	case config == nil || StringValue(config.FunctionArn) != arn || StringValue(config.FunctionName) != name:
		return lambdaImageGuidance(name, "missing or mismatched function identity")
	case config.PackageType != lambdatypes.PackageTypeImage || output.Code == nil || StringValue(output.Code.ImageUri) == "":
		return lambdaImageGuidance(name, "cannot recover image_uri")
	case config.State == lambdatypes.StateFailed:
		return lambdaImageGuidance(name, "its creation failed; recreate it or select a different function_name")
	case config.LastUpdateStatus == lambdatypes.LastUpdateStatusFailed:
		// Lambda still runs the previous code, so this may not describe it.
		return lambdaImageGuidance(name, "its last update failed; update it successfully or select a different function_name")
	case !lambdaStateSettled(config.State) || config.LastUpdateStatus != lambdatypes.LastUpdateStatusSuccessful:
		return lambdaImageGuidance(name, "retry after the function and its last update are stable")
	case config.Environment != nil && (len(config.Environment.Variables) != 0 || config.Environment.Error != nil):
		return lambdaImageGuidance(name, "refusing to export environment variables; select a different function_name")
	case output.TagsError != nil || (config.ImageConfigResponse != nil && config.ImageConfigResponse.Error != nil):
		return lambdaImageGuidance(name, "incomplete tags or image configuration")
	}
	// ARN is the existing Terraformer selector. Import by function name so
	// the AWS provider initializes its native ID and null timeouts on read.
	r := terraformutils.NewResource(arn, name, "aws_lambda_function", "aws", map[string]string{"function_name": name}, lambdaAllowEmptyValues, nil)
	r.InstanceState.Meta = map[string]any{tfcompat.MetaKeyImportBeforeRead: true, "import_id": name}
	g.Resources = append(g.Resources, r)
	return nil
}

// A deployment can change between discovery and provider refresh. Reject
// the entire publication rather than keeping a partial or sensitive state.
func validateLambdaImageState(r terraformutils.Resource) error {
	attrs := r.InstanceState.Attributes
	if attrs["package_type"] != "Image" || attrs["image_uri"] == "" || attrs["role"] == "" || attrs["function_name"] != r.InstanceState.ID {
		return fmt.Errorf("refreshing Lambda image function %s: incomplete provider refresh", r.ResourceName)
	}
	if count := attrs["environment.0.variables.%"]; count != "" && count != "0" {
		return fmt.Errorf("refreshing Lambda image function %s: refusing to publish newly added environment variables", r.ResourceName)
	}
	return nil
}
