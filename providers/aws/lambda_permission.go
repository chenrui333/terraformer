// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/chenrui333/terraformer/terraformutils"
)

func (g *LambdaGenerator) InitialCleanup() { g.filterLambda(true) }

func (g *LambdaGenerator) PostRefreshCleanup() {
	g.filterLambda(false)
	resolveAWSAddressCollisions(g.Resources)
}

// The provider keeps only the Sid as the permission ID. Generic deduplication
// by type and ID would discard grants on other functions and aliases.
func (g *LambdaGenerator) filterLambda(initial bool) {
	if len(g.Filter) == 0 {
		return
	}
	type identity struct{ typ, id, function, qualifier string }
	seen := make(map[identity]bool, len(g.Resources))
	g.Resources = slices.DeleteFunc(g.Resources, func(r terraformutils.Resource) bool {
		for _, filter := range g.Filter {
			if (filter.FieldPath == "id") == initial && !filter.Filter(r) {
				return true
			}
		}
		key := identity{typ: r.InstanceInfo.Type, id: r.InstanceState.ID}
		if key.typ == "aws_lambda_permission" {
			key.function = r.InstanceState.Attributes["function_name"]
			key.qualifier = r.InstanceState.Attributes["qualifier"]
		}
		if seen[key] {
			return true
		}
		seen[key] = true
		return false
	})
}

func (g *LambdaGenerator) addFunctionPermissions(svc *lambdaSDKReader, arn, name string, shortName bool, qualifiers map[string]bool) error {
	// Versions and aliases have independent policies. Don't enumerate every
	// published version unless the caller selected its qualifier.
	if len(qualifiers) == 0 {
		return g.addFunctionPolicy(svc, arn, name, shortName, "")
	}
	for qualifier := range qualifiers {
		if err := g.addFunctionPolicy(svc, arn, name, shortName, qualifier); err != nil {
			return err
		}
	}
	return nil
}

func (g *LambdaGenerator) addFunctionPolicy(svc *lambdaSDKReader, arn, name string, shortName bool, qualifier string) error {
	input := &lambda.GetPolicyInput{FunctionName: &arn}
	resourceARN, importName := arn, name
	if qualifier != "" {
		input.Qualifier = &qualifier
		resourceARN += ":" + qualifier
		importName += ":" + qualifier
	}
	output, err := svc.GetPolicy(context.TODO(), input)
	if err != nil {
		if lambdaResourceNotFound(err) {
			return nil
		}
		return err
	}
	var policy struct {
		Statement []map[string]any
	}
	if err := json.Unmarshal([]byte(aws.ToString(output.Policy)), &policy); err != nil {
		return fmt.Errorf("decoding Lambda function policy for %s: %w", name, err)
	}
	for _, statement := range policy.Statement {
		sid, _ := statement["Sid"].(string)
		if sid == "" || !lambdaPermissionSupported(statement, resourceARN) {
			continue
		}
		attrs := map[string]string{"statement_id": sid, "function_name": arn}
		if shortName {
			attrs["function_name"] = name
		}
		if qualifier != "" {
			attrs["qualifier"] = qualifier
		}
		r := terraformutils.NewResource(sid, lambdaResourceNameWithLengths(name, qualifier, sid),
			"aws_lambda_permission", "aws", attrs, lambdaAllowEmptyValues, nil)
		r.InstanceState.Meta = map[string]any{"import_id": importName + "/" + sid}
		g.Resources = append(g.Resources, r)
	}
	return nil
}

// Only emit grants the provider can reconstruct without broadening access.
// EventSourceToken is deliberately excluded: it would be written to HCL.
func lambdaPermissionSupported(s map[string]any, arn string) bool {
	action, _ := s["Action"].(string)
	if action == "" || s["Effect"] != "Allow" || s["Resource"] != arn || s["NotPrincipal"] != nil || s["NotAction"] != nil || s["NotResource"] != nil {
		return false
	}
	switch principal := s["Principal"].(type) {
	case string:
		if principal != "*" {
			return false
		}
	case map[string]any:
		account, _ := principal["AWS"].(string)
		service, _ := principal["Service"].(string)
		if len(principal) != 1 || (account == "" && service == "") {
			return false
		}
	default:
		return false
	}
	if _, ok := s["Condition"]; !ok {
		return true
	}
	conditions, ok := s["Condition"].(map[string]any)
	if !ok {
		return false
	}
	for operator, raw := range conditions {
		fields, ok := raw.(map[string]any)
		if !ok || len(fields) == 0 {
			return false
		}
		for key, value := range fields {
			if text, _ := value.(string); text == "" {
				return false
			}
			// Function URLs create two public grants. A matching statement
			// ID alone does not imply ownership of a standalone permission.
			public := s["Principal"] == "*" && len(conditions) == 1 && len(fields) == 1
			switch operator + "/" + key {
			case "StringEquals/AWS:SourceAccount", "StringEquals/aws:PrincipalOrgID", "ArnLike/AWS:SourceArn":
			case "StringEquals/lambda:FunctionUrlAuthType":
				if public && s["Sid"] == "FunctionURLAllowPublicAccess" && action == "lambda:InvokeFunctionUrl" && value == "NONE" {
					return false
				}
			case "Bool/lambda:InvokedViaFunctionUrl":
				if value != "true" || (public && s["Sid"] == "FunctionURLAllowInvokeAction" && action == "lambda:InvokeFunction") {
					return false
				}
			default:
				return false
			}
		}
	}
	return true
}
