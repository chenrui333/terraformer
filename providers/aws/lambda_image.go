// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

// Keep broad and mixed package imports backward compatible. Only an explicit
// Image selector opts in to the stricter source and environment checks.
func (g *LambdaGenerator) lambdaImagesOnly() bool {
	packages := awsTypedFilterValues(g.Filter, "lambda_function", "package_type")
	return len(packages) == 1 && packages[string(lambdatypes.PackageTypeImage)]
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
		return fmt.Errorf("Lambda image function %s: missing or mismatched function identity", name)
	case config.PackageType != lambdatypes.PackageTypeImage || output.Code == nil || StringValue(output.Code.ImageUri) == "":
		return fmt.Errorf("Lambda image function %s: cannot recover image_uri", name)
	case config.State != lambdatypes.StateActive || config.LastUpdateStatus != lambdatypes.LastUpdateStatusSuccessful:
		return fmt.Errorf("Lambda image function %s: retry after the function and its last update are stable", name)
	case config.Environment != nil && (len(config.Environment.Variables) != 0 || config.Environment.Error != nil):
		return fmt.Errorf("Lambda image function %s: refusing to export environment variables; select a different function_name", name)
	case output.TagsError != nil || (config.ImageConfigResponse != nil && config.ImageConfigResponse.Error != nil):
		return fmt.Errorf("Lambda image function %s: incomplete tags or image configuration", name)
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
		return fmt.Errorf("Lambda image function %s: incomplete provider refresh", r.ResourceName)
	}
	if count := attrs["environment.0.variables.%"]; count != "" && count != "0" {
		return fmt.Errorf("Lambda image function %s: refusing to publish newly added environment variables", r.ResourceName)
	}
	return nil
}
