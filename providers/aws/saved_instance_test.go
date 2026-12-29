// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// Saved plans do not run the hook that leaves such an instance out.
func TestSavedInstanceWithLostTemplateVersion(t *testing.T) {
	lost, kept := `{"launch_template":[{"id":"lt-1","version":""}]}`, `{"launch_template":[{"id":"lt-1","version":"3"}]}`
	var refused []string
	for _, tc := range []struct {
		name, typed string
		flat        map[string]string
	}{
		{"lost", lost, nil}, {"null", `{"launch_template":[{"id":"lt-1","version":null}]}`, nil},
		{"lost, flat", "", map[string]string{"launch_template.0.id": "lt-1"}},
		{"kept", kept, nil}, {"kept, flat", "", map[string]string{"launch_template.0.id": "lt-1", "launch_template.0.version": "3"}},
		{"no template", `{"launch_template":[]}`, nil},
	} {
		r := terraformutils.NewResource("i-1", "web", "aws_instance", "aws", tc.flat, nil, nil)
		if tc.typed != "" {
			r.InstanceState.TypedAttributes = []byte(tc.typed)
		}
		if (&AWSProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"ec2_instance": {r}}) != nil {
			refused = append(refused, tc.name)
		}
	}
	if want := []string{"lost", "null", "lost, flat"}; !slices.Equal(refused, want) {
		t.Errorf("refused %q, want %q", refused, want)
	}
	incomplete := terraformutils.Resource{InstanceInfo: terraformutils.NewSimpleResource("i-1", "web", "aws_instance", "aws", nil).InstanceInfo}
	if err := (&AWSProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"ec2_instance": {incomplete}}); err != nil {
		t.Error(err)
	}
}
