// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"maps"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// AWS provider 6.75.0 reads these arguments, but rejects a configuration that
// sets both of a pair.
func TestCloudFormationConflictingArguments(t *testing.T) {
	const role = "arn:aws:iam::123456789012:role/admin"
	for _, tc := range []struct {
		name, kind string
		item       map[string]any
		want       []string
		wantRole   string
	}{
		{"instance", "aws_cloudformation_stack_set_instance", map[string]any{"region": "us-east-1", "stack_set_instance_region": "us-east-1"}, []string{"stack_set_instance_region"}, role},
		{"instance from an older provider", "aws_cloudformation_stack_set_instance", map[string]any{"region": "us-east-1"}, []string{"region"}, role},
		{"service-managed set", "aws_cloudformation_stack_set", map[string]any{"administration_role_arn": role, "execution_role_name": "execution", "auto_deployment": []any{map[string]any{"enabled": "true"}}}, []string{"auto_deployment"}, ""},
		{"self-managed set", "aws_cloudformation_stack_set", map[string]any{"administration_role_arn": role, "execution_role_name": "execution"}, []string{"administration_role_arn", "execution_role_name"}, role},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := terraformutils.NewResource("set:1", "set", tc.kind, "aws", map[string]string{"administration_role_arn": role}, nil, nil)
			r.Item = tc.item
			g := CloudFormationGenerator{}
			g.Resources = []terraformutils.Resource{r}
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			if got := slices.Sorted(maps.Keys(r.Item)); !slices.Equal(got, tc.want) {
				t.Errorf("arguments = %q, want %q", got, tc.want)
			}
			// Configuration and state must agree, or the first plan has a change.
			if got := r.InstanceState.Attributes["administration_role_arn"]; got != tc.wantRole {
				t.Errorf("role in state = %q, want %q", got, tc.wantRole)
			}
		})
	}
}
