// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
)

func lambdaLayerPermissionID(layer string, version int64) string {
	return layer + "," + strconv.FormatInt(version, 10)
}

func (g *LambdaGenerator) addLayerPermission(svc *lambdaSDKReader, name string, version lambdatypes.LayerVersionsListItem) error {
	output, err := svc.GetLayerVersionPolicy(context.TODO(), &lambda.GetLayerVersionPolicyInput{
		LayerName: &name, VersionNumber: &version.Version,
	})
	if err != nil {
		if lambdaResourceNotFound(err) {
			return nil
		}
		return err
	}
	attributes, err := lambdaLayerPermissionAttributes(aws.ToString(output.Policy), aws.ToString(version.LayerVersionArn))
	if err != nil {
		return fmt.Errorf("decoding Lambda layer policy for %s version %d: %w", name, version.Version, err)
	}
	if attributes == nil {
		return nil
	}
	attributes["layer_name"] = name
	attributes["version_number"] = strconv.FormatInt(version.Version, 10)
	g.Resources = append(g.Resources, terraformutils.NewResource(
		lambdaLayerPermissionID(name, version.Version), lambdaResourceNameWithLengths(name, attributes["version_number"]),
		"aws_lambda_layer_version_permission", "aws", attributes, lambdaAllowEmptyValues, nil,
	))
	return nil
}

var lambdaLayerAccountRoot = lazyregexp.New(`^arn:aws[a-z0-9-]*:iam::([0-9]{12}):root$`)

func lambdaLayerPermissionAttributes(policy, versionARN string) (map[string]string, error) {
	var doc struct {
		Statements []map[string]any `json:"Statement"`
	}
	if err := json.Unmarshal([]byte(policy), &doc); err != nil {
		return nil, err
	}
	// The AWS provider keys permissions by layer and version (not Sid),
	// and its read always selects the first statement. Never claim a subset.
	if len(doc.Statements) != 1 {
		return nil, nil
	}
	s := doc.Statements[0]
	sid, _ := s["Sid"].(string)
	if sid == "" || s["Effect"] != "Allow" || s["Action"] != "lambda:GetLayerVersion" || s["Resource"] != versionARN {
		return nil, nil
	}
	attrs := map[string]string{"action": "lambda:GetLayerVersion", "statement_id": sid}
	if s["Principal"] == "*" {
		attrs["principal"] = "*"
	} else {
		principal, _ := s["Principal"].(map[string]any)
		root, _ := principal["AWS"].(string)
		match := lambdaLayerAccountRoot.FindStringSubmatch(root)
		if len(principal) != 1 || match == nil {
			return nil, nil
		}
		attrs["principal"] = match[1]
	}
	if condition, ok := s["Condition"]; ok {
		conditions, _ := condition.(map[string]any)
		equals, _ := conditions["StringEquals"].(map[string]any)
		org, _ := equals["aws:PrincipalOrgID"].(string)
		if attrs["principal"] != "*" || len(conditions) != 1 || len(equals) != 1 || org == "" {
			return nil, nil
		}
		attrs["organization_id"] = org
	}
	return attrs, nil
}
