// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
)

func TestNewPipesPipeResource(t *testing.T) {
	tests := []struct {
		name     string
		pipeName string
		wantOK   bool
	}{
		{name: "pipe", pipeName: "orders", wantOK: true},
		{name: "empty pipe skipped", pipeName: "", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resource, ok := newPipesPipeResource(tt.pipeName)
			if ok != tt.wantOK {
				t.Fatalf("newPipesPipeResource() ok = %t, want %t", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if resource.InstanceState.ID != tt.pipeName {
				t.Fatalf("resource ID = %q, want %q", resource.InstanceState.ID, tt.pipeName)
			}
			if resource.InstanceInfo.Type != "aws_pipes_pipe" {
				t.Fatalf("resource type = %q, want aws_pipes_pipe", resource.InstanceInfo.Type)
			}
		})
	}
}

func TestPipesWithHTTPCredentialsAreNotImported(t *testing.T) {
	g := &PipesGenerator{}
	for name, header := range map[string]string{"safe": "X-Source", "secret": "X-Api-Key"} {
		pipe, _ := newPipesPipeResource(name)
		pipe.InstanceState.Attributes["target_parameters.0.http_parameters.0.header_parameters."+header] = "value"
		pipe.InstanceState.Attributes["target_parameters.0.http_parameters.0.header_parameters.%"] = "1"
		g.Resources = append(g.Resources, pipe)
	}
	if err := credentialtest.Convert(g); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "safe" {
		t.Fatalf("unexpected pipes after cleanup: %#v", g.Resources)
	}
}
