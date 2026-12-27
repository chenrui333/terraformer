// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestEksWorkloadDiscovery(t *testing.T) {
	const principal = "arn:aws:iam::123456789012:role/team/readers"
	const policy = "arn:aws:eks::aws:cluster-access-policy/AmazonEKSViewPolicy"
	const association = "team#" + principal + "#" + policy
	g := EksGenerator{AWSService: discoveryService(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/clusters/team/node-groups":
			return discoveryXML(200, `{"nodegroups":["blue-batch","batch"]}`)
		case "/clusters/team-blue/node-groups":
			return discoveryXML(200, `{"nodegroups":["batch"]}`)
		case "/clusters/team/identity-provider-configs":
			return discoveryXML(200, `{"identityProviderConfigs":[{"type":"other","name":"legacy"},{"type":"oidc","name":"login"}]}`)
		case "/clusters/team/pod-identity-associations":
			switch req.URL.Query().Get("nextToken") {
			case "":
				return discoveryXML(200, `{"associations":[{"associationId":"a-owned","ownerArn":"arn:aws:eks:us-east-1:123456789012:addon/team/vpc-cni/id"}],"nextToken":"more"}`)
			case "more":
				return discoveryXML(200, `{"associations":[{"associationId":"a-1","namespace":"apps","serviceAccount":"reader"}]}`)
			}
		case "/clusters/team/access-entries":
			return discoveryXML(200, `{"accessEntries":["arn:aws:iam::123456789012:role/other","`+principal+`"]}`)
		case "/clusters/team/access-entries/" + principal + "/access-policies":
			return discoveryXML(200, `{"associatedAccessPolicies":[{"policyArn":"`+policy+`"}]}`)
		}
		t.Fatalf("unexpected parent, sibling or principal request: %s", req.URL)
		return nil, nil
	})}
	if err := g.ParseFilters([]string{
		"aws_eks_node_group='team:blue-batch':'team:batch':'team-blue:batch'",
		"Type=eks_identity_provider_config;Name=cluster_name;Value=team",
		"Type=eks_pod_identity_association;Name=cluster_name;Value=team",
		"eks_access_policy_association='" + association + "'",
	}); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	var ids []string
	names := map[string]bool{}
	for _, r := range g.Resources {
		ids = append(ids, r.InstanceState.ID)
		if r.InstanceInfo.Type == "aws_eks_node_group" {
			if names[r.ResourceName] {
				t.Fatalf("node groups share address %q", r.ResourceName)
			}
			names[r.ResourceName] = true
		}
	}
	want := []string{"team:blue-batch", "team:batch", "team-blue:batch", "team:login", "team,a-1", association}
	slices.Sort(ids)
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Fatalf("discovered %q, want %q", ids, want)
	}
}

func TestEksWorkloadSelectorIntersections(t *testing.T) {
	for _, tc := range []struct {
		name    string
		filters []string
		want    string
	}{
		{"global cluster", []string{"eks_node_group='team:batch':'other:batch'", "Name=cluster_name;Value=team"}, "team:batch"},
		{"typed and global IDs", []string{"eks_node_group='team:batch':'other:batch'", "Name=id;Value='team:batch'"}, "team:batch"},
		{"repeated IDs", []string{"eks_node_group='team:batch'", "aws_eks_node_group='other:batch'"}, ""},
		{"child name", []string{"eks_node_group='other:core'", "Type=eks_node_group;Name=node_group_name;Value=batch"}, ""},
		{"different cluster", []string{"eks_node_group='other:batch'", "Type=eks_node_group;Name=cluster_name;Value=team"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := EksGenerator{AWSService: discoveryService(func(req *http.Request) (*http.Response, error) {
				if tc.want == "" || req.URL.Path != "/clusters/team/node-groups" {
					t.Fatalf("queried excluded cluster: %s", req.URL)
				}
				return discoveryXML(200, `{"nodegroups":["batch"]}`)
			})}
			if err := g.ParseFilters(tc.filters); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			g.InitialCleanup()
			if tc.want != "" && (len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != tc.want) {
				t.Fatalf("missing selected group %s", tc.want)
			}
		})
	}
}

func TestEksClusterAndEntryFilters(t *testing.T) {
	const role = "arn:aws:iam::123456789012:role/team/reader"
	g := EksGenerator{AWSService: discoveryService(func(req *http.Request) (*http.Response, error) {
		switch req.URL.RequestURI() {
		case "/clusters":
			return discoveryXML(200, `{"clusters":["unrelated","parent"],"nextToken":"clusters"}`)
		case "/clusters?nextToken=clusters":
			return discoveryXML(200, `{"clusters":["child"]}`)
		case "/clusters/child/access-entries":
			return discoveryXML(200, `{"accessEntries":["arn:aws:iam::123456789012:role/ignored"],"nextToken":"entries"}`)
		case "/clusters/child/access-entries?nextToken=entries":
			return discoveryXML(200, `{"accessEntries":["`+role+`"]}`)
		}
		t.Fatalf("access entry filter leaked to another cluster or policy: %s", req.URL)
		return nil, nil
	})}
	if err := g.ParseFilters([]string{"aws_vpc=vpc-abc", "eks_cluster=parent", "aws_eks_access_entry='child:" + role + "'"}); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "parent" || g.Resources[1].InstanceState.ID != "child:"+role {
		t.Fatalf("wrong parent or entry: %v", g.Resources)
	}
}

func TestEksWorkloadPaginationErrors(t *testing.T) {
	for _, tc := range []struct{ resource, operation string }{
		{"eks_cluster", "ListClusters"},
		{"eks_node_group", "ListNodegroups"},
		{"eks_addon", "ListAddons"},
		{"eks_identity_provider_config", "ListIdentityProviderConfigs"},
		{"eks_pod_identity_association", "ListPodIdentityAssociations"},
		{"eks_fargate_profile", "ListFargateProfiles"},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			calls := 0
			g := EksGenerator{AWSService: discoveryService(func(req *http.Request) (*http.Response, error) {
				calls++
				if calls > 2 || calls == 2 && req.URL.Query().Get("nextToken") != "again" {
					t.Fatalf("bad pagination request %d: %s", calls, req.URL)
				}
				return discoveryXML(200, `{"nextToken":"again"}`)
			})}
			if err := g.ParseFilters([]string{"Type=" + tc.resource + ";Name=cluster_name;Value=team"}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err == nil || !strings.Contains(err.Error(), tc.operation+": repeated") {
				t.Fatalf("repeated page not rejected: %v", err)
			}
		})
	}
}

func TestEksNamedClusterInAnotherRegion(t *testing.T) {
	missing := func() (*http.Response, error) {
		resp, err := discoveryXML(404, `{"message":"No cluster found for name: team."}`)
		resp.Header.Set("X-Amzn-ErrorType", "ResourceNotFoundException")
		return resp, err
	}
	for _, kind := range []string{"node_group", "addon", "fargate_profile", "identity_provider_config",
		"pod_identity_association", "access_entry", "access_policy_association"} {
		t.Run(kind, func(t *testing.T) {
			g := EksGenerator{AWSService: discoveryService(func(*http.Request) (*http.Response, error) { return missing() })}
			if err := g.ParseFilters([]string{"Type=eks_" + kind + ";Name=cluster_name;Value=team"}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err != nil || len(g.Resources) != 0 {
				t.Fatalf("cluster in another region stopped the import: %v, %v", g.Resources, err)
			}
		})
	}
	for _, tc := range []struct {
		name    string
		filters []string
		respond func(*http.Request) (*http.Response, error)
	}{
		{"denied", nil, func(*http.Request) (*http.Response, error) {
			resp, err := discoveryXML(403, `{"message":"denied"}`)
			resp.Header.Set("X-Amzn-ErrorType", "AccessDeniedException")
			return resp, err
		}},
		{"second page", nil, func(r *http.Request) (*http.Response, error) {
			if r.URL.RawQuery != "" {
				return missing()
			}
			return discoveryXML(200, `{"nodegroups":[],"nextToken":"more"}`)
		}},
		{"second type", []string{"Type=eks_addon;Name=cluster_name;Value=team"}, func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/addons") {
				return missing()
			}
			return discoveryXML(200, `{"nodegroups":["batch"]}`)
		}},
		{"listed cluster", []string{"eks_cluster=team"}, func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/clusters" {
				return missing()
			}
			return discoveryXML(200, `{"clusters":["team"]}`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := EksGenerator{AWSService: discoveryService(tc.respond)}
			if err := g.ParseFilters(append(tc.filters, "Type=eks_node_group;Name=cluster_name;Value=team")); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); err == nil {
				t.Fatal("published an incomplete inventory")
			}
		})
	}
}

func TestEksWorkloadOwnership(t *testing.T) {
	g := EksGenerator{}
	g.ProviderName = "aws"
	add := func(typ, id string, attrs map[string]string) {
		g.Resources = append(g.Resources, terraformutils.NewResource(id, id, "aws_eks_"+typ, "aws", attrs, nil, nil))
	}
	add("node_group", "team:nodes", map[string]string{"status": "ACTIVE", "cluster_name": "team", "node_role_arn": "role/nodes"})
	add("fargate_profile", "team:apps", map[string]string{"status": "ACTIVE", "cluster_name": "team", "pod_execution_role_arn": "role/apps"})
	add("access_entry", "team:role/nodes", map[string]string{"cluster_name": "team", "principal_arn": "role/nodes", "type": "EC2_LINUX"})
	add("access_entry", "other:role/nodes", map[string]string{"cluster_name": "other", "principal_arn": "role/nodes", "type": "EC2_LINUX"})
	add("access_entry", "team:role/apps", map[string]string{"cluster_name": "team", "principal_arn": "role/apps", "type": "FARGATE_LINUX"})
	add("access_entry", "team:role/readers", map[string]string{"cluster_name": "team", "principal_arn": "role/readers", "type": "STANDARD"})
	add("node_group", "team:degraded", map[string]string{"status": "DEGRADED", "cluster_name": "team", "node_role_arn": "role/degraded"})
	add("access_entry", "team:role/degraded", map[string]string{"cluster_name": "team", "principal_arn": "role/degraded", "type": "EC2_LINUX"})
	add("node_group", "team:rolling", map[string]string{"status": "UPDATING"})
	add("node_group", "team:new", map[string]string{"status": "CREATING"})
	add("node_group", "team:old", map[string]string{"status": "DELETING"})
	add("identity_provider_config", "team:new", map[string]string{"status": "CREATING"})
	add("fargate_profile", "team:broken", map[string]string{"status": "CREATE_FAILED"})
	skips := &importreport.Skips{}
	g.CollectSkips(skips)
	g.Filter = []terraformutils.ResourceFilter{{ServiceName: "eks_node_group", FieldPath: "id", AcceptableValues: []string{
		"team:nodes", "team:degraded", "team:rolling", "team:new", "team:old",
	}}}
	g.PostRefreshCleanup()
	var ids []string
	for _, resource := range g.Resources {
		ids = append(ids, resource.InstanceState.ID)
	}
	want := []string{"team:nodes", "team:apps", "other:role/nodes", "team:role/readers", "team:degraded", "team:rolling"}
	if !slices.Equal(ids, want) {
		t.Fatalf("retained %q, want %q", ids, want)
	}
	if got, want := skips.All(), []importreport.Skip{
		{Reason: importreport.ReasonDeleted, Type: "aws_eks_node_group", Objects: 1, Requested: true},
		{Reason: importreport.ReasonNotReady, Type: "aws_eks_fargate_profile", Objects: 1},
		{Reason: importreport.ReasonNotReady, Type: "aws_eks_identity_provider_config", Objects: 1},
		{Reason: importreport.ReasonNotReady, Type: "aws_eks_node_group", Objects: 1, Requested: true},
		{Reason: importreport.ReasonProviderManaged, Type: "aws_eks_access_entry", Objects: 3},
	}; !slices.Equal(got, want) {
		t.Errorf("counted %v, want %v", got, want)
	}
}

func TestEksWorkloadReferences(t *testing.T) {
	const principal = "arn:aws:iam::123456789012:role/team/readers"
	g := EksGenerator{}
	add := func(typ, name string, item map[string]any) {
		r := terraformutils.NewSimpleResource(name, name, "aws_eks_"+typ, "aws", nil)
		r.Item = item
		g.Resources = append(g.Resources, r)
	}
	policy := map[string]any{"cluster_name": "team", "principal_arn": principal}
	orphan := map[string]any{"cluster_name": "standalone", "principal_arn": principal}
	add("access_policy_association", "view", policy)
	add("access_policy_association", "standalone-view", orphan)
	add("access_entry", "team-readers", map[string]any{"cluster_name": "team", "principal_arn": principal})
	add("access_entry", "other-readers", map[string]any{"cluster_name": "other", "principal_arn": principal})
	for _, typ := range []string{"node_group", "fargate_profile", "pod_identity_association", "identity_provider_config"} {
		add(typ, typ, map[string]any{"cluster_name": "team"})
	}
	add("cluster", "platform", map[string]any{"name": "team"})
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if policy["principal_arn"] != "${aws_eks_access_entry.tfer--team-readers.principal_arn}" || orphan["principal_arn"] != principal || orphan["cluster_name"] != "standalone" {
		t.Fatalf("wrong access policy ownership: %v %v", policy, orphan)
	}
	for _, r := range g.Resources {
		switch r.ResourceName {
		case "tfer--standalone-view", "tfer--other-readers", "tfer--platform":
			continue
		}
		if got := r.Item["cluster_name"]; got != "${aws_eks_cluster.tfer--platform.name}" {
			t.Errorf("wrong cluster reference on %s: %v", r.InstanceInfo.Type, got)
		}
	}
}

func TestEksNodeGroupAlternatives(t *testing.T) {
	for _, percentage := range []bool{false, true} {
		template := map[string]any{"id": "lt-0123456789abcdef0", "version": "2"}
		update := map[string]any{"max_unavailable": "1", "max_unavailable_percentage": "0"}
		if percentage {
			template["name"] = "workers"
			update["max_unavailable"], update["max_unavailable_percentage"] = "0", "25"
		}
		scaling := map[string]any{"desired_size": "0", "min_size": "0", "max_size": "4"}
		item := map[string]any{
			"node_group_name": "workers-123", "node_group_name_prefix": "workers-",
			"launch_template": []any{template}, "update_config": []any{update}, "scaling_config": []any{scaling},
		}
		eksNodeGroupConfig(item)
		if item["node_group_name_prefix"] != nil || scaling["min_size"] != "0" || scaling["desired_size"] != "0" || len(update) != 1 || len(template) != 2 {
			t.Fatalf("invalid node group: %v", item)
		}
		if percentage && (template["id"] != "lt-0123456789abcdef0" || update["max_unavailable_percentage"] != "25") {
			t.Fatalf("lost percentage or template ID: %v", item)
		}
		if !percentage && (template["id"] != "lt-0123456789abcdef0" || update["max_unavailable"] != "1") {
			t.Fatalf("lost count or template ID: %v", item)
		}
	}
}
