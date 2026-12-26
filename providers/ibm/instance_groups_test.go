// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

const (
	instanceGroupsPath        = "/instance_groups"
	instanceGroupManagerPath  = "/instance_groups/ig-1/managers/m-1"
	instanceGroupManager2Path = "/instance_groups/ig-1/managers/m-2"
	instanceGroupPolicyPath   = "/instance_groups/ig-1/managers/m-1/policies/p-1"
	instanceGroupsBody        = `{"instance_groups":[{"id":"ig-1","name":"group","managers":[{"id":"m-1"}]}]}`
	unnamedManagerBody        = `{"id":"m-1","policies":[{"id":"p-1"}]}`
	instanceGroupPolicyBody   = `{"id":"p-1"}`
	instanceGroupTestDeadline = 10 * time.Second
)

func jsonResponse(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = strings.NewReader(body).WriteTo(w)
	}
}

func instanceGroupRoutes(managerBody string) map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		instanceGroupsPath:       jsonResponse(instanceGroupsBody),
		instanceGroupManagerPath: jsonResponse(managerBody),
		instanceGroupPolicyPath:  jsonResponse(instanceGroupPolicyBody),
	}
}

// newInstanceGroupTestSession serves routes; any other path fails with HTTP 500.
func newInstanceGroupTestSession(t *testing.T, routes map[string]http.HandlerFunc) *vpcv1.VpcV1 {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if route, ok := routes[r.URL.Path]; ok {
			route(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"errors":[{"message":"boom"}]}`))
	}))
	t.Cleanup(server.Close)

	sess, err := vpcv1.NewVpcV1(&vpcv1.VpcV1Options{
		URL:           server.URL,
		Authenticator: &core.NoAuthAuthenticator{},
	})
	if err != nil {
		t.Fatalf("creating VPC client: %v", err)
	}
	return sess
}

func runInstanceGroups(t *testing.T, g *InstanceGroupGenerator, sess *vpcv1.VpcV1) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- g.handleInstanceGroups(t.Context(), sess) }()
	select {
	case err := <-done:
		return err
	case <-time.After(instanceGroupTestDeadline):
		t.Fatal("instance group import did not return")
		return nil
	}
}

func resourcesByType(resources []terraformutils.Resource) map[string]terraformutils.Resource {
	byType := map[string]terraformutils.Resource{}
	for _, resource := range resources {
		byType[resource.InstanceInfo.Type] = resource
	}
	return byType
}

func TestInstanceGroupsPropagateAPIErrors(t *testing.T) {
	tests := map[string]struct {
		failPath string
		want     string
	}{
		"list instance groups": {failPath: instanceGroupsPath, want: "error fetching InstanceGroups"},
		"get manager":          {failPath: instanceGroupManagerPath, want: "error getting InstanceGroup Manager:"},
		"get manager policy":   {failPath: instanceGroupPolicyPath, want: "error getting InstanceGroup Manager Policy"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			routes := instanceGroupRoutes(unnamedManagerBody)
			delete(routes, tt.failPath)
			g := &InstanceGroupGenerator{}
			err := runInstanceGroups(t, g, newInstanceGroupTestSession(t, routes))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected error containing %q, got %v", tt.want, err)
			}
		})
	}
}

func TestInstanceGroupsKeepIDOrder(t *testing.T) {
	routes := instanceGroupRoutes(`{"id":"m-1","policies":[{"id":"p-2"},{"id":"p-1"}]}`)
	routes[instanceGroupManager2Path] = jsonResponse(`{"id":"m-2"}`)
	routes[instanceGroupsPath] = jsonResponse(`{"instance_groups":[{"id":"ig-1","name":"group","managers":[{"id":"m-2"},{"id":"m-1"}]}]}`)
	routes["/instance_groups/ig-1/managers/m-1/policies/p-2"] = jsonResponse(`{"id":"p-2"}`)
	g := &InstanceGroupGenerator{}
	if err := runInstanceGroups(t, g, newInstanceGroupTestSession(t, routes)); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range g.Resources {
		ids = append(ids, r.InstanceState.ID)
	}
	want := []string{"ig-1", "ig-1/m-1", "ig-1/m-1/p-1", "ig-1/m-1/p-2", "ig-1/m-2"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("resources = %v, want %v", ids, want)
	}
}

func TestInstanceGroupsChildNamesAndDependencies(t *testing.T) {
	tests := map[string]struct {
		managerBody string
		managerName string
	}{
		"unnamed manager": {managerBody: unnamedManagerBody, managerName: "id_m-1"},
		"named manager":   {managerBody: `{"id":"m-1","name":"web-manager","policies":[{"id":"p-1"}]}`, managerName: "web-manager"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			g := &InstanceGroupGenerator{}
			if err := runInstanceGroups(t, g, newInstanceGroupTestSession(t, instanceGroupRoutes(tt.managerBody))); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			byType := resourcesByType(g.Resources)
			if len(g.Resources) != 3 {
				t.Fatalf("expected 3 resources, got %d", len(g.Resources))
			}
			wantNames := map[string]string{
				"ibm_is_instance_group":                "group",
				"ibm_is_instance_group_manager":        tt.managerName,
				"ibm_is_instance_group_manager_policy": "id_p-1",
			}
			for resourceType, name := range wantNames {
				if got := byType[resourceType].ResourceName; got != terraformutils.TfSanitize(name) {
					t.Errorf("%s: expected resource name %q, got %q", resourceType, terraformutils.TfSanitize(name), got)
				}
			}

			wantDependsOn := []string{
				"ibm_is_instance_group." + byType["ibm_is_instance_group"].ResourceName,
				"ibm_is_instance_group_manager." + byType["ibm_is_instance_group_manager"].ResourceName,
			}
			gotDependsOn := byType["ibm_is_instance_group_manager_policy"].AdditionalFields["depends_on"]
			if !reflect.DeepEqual(gotDependsOn, wantDependsOn) {
				t.Fatalf("expected policy depends_on %v, got %v", wantDependsOn, gotDependsOn)
			}
		})
	}
}
