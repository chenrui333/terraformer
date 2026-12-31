// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/inventory"
)

type tagRead struct {
	kind, id string
	unowned  bool // The list alone does not prove the owner.
	list     map[string]string
	tags     string // The name of the operation or the path of the request.
	body     string // %t stands for the tag list.
	tag      string
}

func tagReads() []tagRead {
	const (
		scoped = ":us-east-1:123456789012:"
		plan   = "11111111-2222-4333-8444-555555555555"
		ecs    = "arn:aws:ecs" + scoped
		xmlTag = `<Tag><Key>%k</Key><Value>private-response</Value></Tag>`
		awsTag = `{"Key":"%k","Value":"private-response"}`
		ecsTag = `{"key":"%k","value":"private-response"}`
	)
	query := func(action, body string) string {
		return "<" + action + "Response><" + action + "Result>" + body + "</" + action + "Result></" + action + "Response>"
	}
	workers := `{"capacityProviderArn":"` + ecs + `capacity-provider/workers","name":"workers","status":"ACTIVE","autoScalingGroupProvider":{"autoScalingGroupArn":"arn:aws:autoscaling` + scoped + `autoScalingGroup:uuid:autoScalingGroupName/pool"}`
	cluster := `{"clusterArn":"` + ecs + `cluster/prod","clusterName":"prod","status":"ACTIVE"`
	return []tagRead{
		{kind: "aws_s3_bucket", id: "logs", tags: "/logs?tagging=", tag: xmlTag, body: `<Tagging><TagSet>%t</TagSet></Tagging>`,
			list: map[string]string{"/": `<ListAllMyBucketsResult><Buckets><Bucket><Name>logs</Name><BucketRegion>us-east-1</BucketRegion></Bucket></Buckets></ListAllMyBucketsResult>`}},
		{kind: "aws_ecs_cluster", id: ecs + "cluster/prod", tags: "DescribeClusters TAGS", tag: ecsTag, body: `{"clusters":[` + cluster + `,"tags":[%t]}]}`,
			list: map[string]string{"ListClusters": `{"clusterArns":["` + ecs + `cluster/prod"]}`, "DescribeClusters": `{"clusters":[` + cluster + `}]}`}},
		{kind: "aws_ecs_capacity_provider", id: ecs + "capacity-provider/workers", unowned: true, tags: "DescribeCapacityProviders TAGS", tag: ecsTag,
			body: `{"capacityProviders":[` + workers + `,"tags":[%t]}]}`,
			list: map[string]string{"ListClusters": `{"clusterArns":[]}`, "DescribeCapacityProviders": `{"capacityProviders":[` + workers + `}]}`}},
		{kind: "aws_backup_vault", id: "archive", tags: "/tags/arn:aws:backup" + scoped + "backup-vault:archive", tag: `"%k":"private-response"`, body: `{"Tags":{%t}}`,
			list: map[string]string{"/backup-vaults": `{"BackupVaultList":[{"BackupVaultName":"archive","BackupVaultArn":"arn:aws:backup` + scoped + `backup-vault:archive","VaultType":"BACKUP_VAULT","VaultState":"AVAILABLE"}]}`}},
		{kind: "aws_backup_plan", id: plan, tags: "/tags/arn:aws:backup" + scoped + "backup-plan:" + plan, tag: `"%k":"private-response"`, body: `{"Tags":{%t}}`,
			list: map[string]string{"/backup/plans": `{"BackupPlansList":[{"BackupPlanId":"` + plan + `","BackupPlanName":"nightly","BackupPlanArn":"arn:aws:backup` + scoped + `backup-plan:` + plan + `"}]}`,
				"/backup/plans/" + plan: `{"BackupPlanId":"` + plan + `","BackupPlan":{"BackupPlanName":"nightly","Rules":[{"RuleName":"daily","TargetBackupVaultName":"archive"}]}}`}},
		{kind: "aws_db_parameter_group", id: "app", tags: "ListTagsForResource arn:aws:rds" + scoped + "pg:app", tag: xmlTag, body: query("ListTagsForResource", `<TagList>%t</TagList>`),
			list: map[string]string{"DescribeDBParameterGroups": query("DescribeDBParameterGroups", `<DBParameterGroups><DBParameterGroup><DBParameterGroupName>app</DBParameterGroupName><DBParameterGroupFamily>postgres16</DBParameterGroupFamily><DBParameterGroupArn>arn:aws:rds`+scoped+`pg:app</DBParameterGroupArn></DBParameterGroup></DBParameterGroups>`)}},
		{kind: "aws_rds_cluster_parameter_group", id: "app", tags: "ListTagsForResource arn:aws:rds" + scoped + "cluster-pg:app", tag: xmlTag, body: query("ListTagsForResource", `<TagList>%t</TagList>`),
			list: map[string]string{"DescribeDBClusterParameterGroups": query("DescribeDBClusterParameterGroups", `<DBClusterParameterGroups><DBClusterParameterGroup><DBClusterParameterGroupName>app</DBClusterParameterGroupName><DBParameterGroupFamily>aurora-mysql8.0</DBParameterGroupFamily><DBClusterParameterGroupArn>arn:aws:rds`+scoped+`cluster-pg:app</DBClusterParameterGroupArn></DBClusterParameterGroup></DBClusterParameterGroups>`)}},
		{kind: "aws_cloudwatch_event_bus", id: "orders", tags: "ListTagsForResource arn:aws:events" + scoped + "event-bus/orders", tag: awsTag, body: `{"Tags":[%t]}`,
			list: map[string]string{"ListEventBuses": `{"EventBuses":[{"Name":"orders","Arn":"arn:aws:events` + scoped + `event-bus/orders"}]}`}},
		{kind: "aws_cloudwatch_event_rule", id: "orders/nightly", tags: "ListTagsForResource arn:aws:events" + scoped + "rule/orders/nightly", tag: awsTag, body: `{"Tags":[%t]}`,
			list: map[string]string{"ListEventBuses": `{"EventBuses":[{"Name":"orders","Arn":"arn:aws:events` + scoped + `event-bus/orders"}]}`,
				"ListRules":    `{"Rules":[{"Name":"nightly","EventBusName":"orders","Arn":"arn:aws:events` + scoped + `rule/orders/nightly","State":"ENABLED","ScheduleExpression":"rate(1 day)"}]}`,
				"DescribeRule": `{"Name":"nightly","EventBusName":"orders","Arn":"arn:aws:events` + scoped + `rule/orders/nightly","CreatedBy":"123456789012"}`}},
		{kind: "aws_scheduler_schedule_group", id: "reports", tags: "/tags/arn:aws:scheduler" + scoped + "schedule-group/reports", tag: awsTag, body: `{"Tags":[%t]}`,
			list: map[string]string{"/schedule-groups": `{"ScheduleGroups":[{"Name":"reports","State":"ACTIVE","Arn":"arn:aws:scheduler` + scoped + `schedule-group/reports"}]}`}},
		{kind: "aws_eks_addon", id: "dev:vpc-cni", unowned: true, tags: "/clusters/dev/addons/vpc-cni", tag: `"%k":"private-response"`,
			body: `{"addon":{"addonName":"vpc-cni","clusterName":"dev","addonArn":"arn:aws:eks` + scoped + `addon/dev/vpc-cni/` + plan + `","status":"ACTIVE","configurationValues":"private-response","tags":{%t}}}`,
			list: map[string]string{"/clusters": `{"clusters":["dev"]}`, "/clusters/dev/addons": `{"addons":["vpc-cni"]}`}},
		{kind: "aws_eks_identity_provider_config", id: "dev:staff", unowned: true, tags: "/clusters/dev/identity-provider-configs/describe", tag: `"%k":"private-response"`,
			body: `{"identityProviderConfig":{"oidc":{"identityProviderConfigName":"staff","clusterName":"dev","identityProviderConfigArn":"arn:aws:eks` + scoped + `identityproviderconfig/dev/oidc/staff/` + plan + `","clientId":"private-response","status":"ACTIVE","tags":{%t}}}}`,
			list: map[string]string{"/clusters": `{"clusters":["dev"]}`, "/clusters/dev/identity-provider-configs": `{"identityProviderConfigs":[{"type":"oidc","name":"staff"}]}`}},
		{kind: "aws_lambda_event_source_mapping", id: plan, tags: "/2017-03-31/tags/arn:aws:lambda" + scoped + "event-source-mapping:" + plan, tag: `"%k":"private-response"`, body: `{"Tags":{%t}}`,
			list: map[string]string{"/2015-03-31/event-source-mappings": `{"EventSourceMappings":[{"UUID":"` + plan + `","EventSourceMappingArn":"arn:aws:lambda` + scoped + `event-source-mapping:` + plan + `","FunctionArn":"arn:aws:lambda` + scoped + `function:orders","EventSourceArn":"arn:aws:sqs` + scoped + `orders","State":"Enabled","BatchSize":10}]}`}},
		{kind: "aws_route53_resolver_firewall_domain_list", id: "rslvr-fdl-0123456789abcdef", tags: "ListTagsForResource arn:aws:route53resolver" + scoped + "firewall-domain-list/rslvr-fdl-0123456789abcdef", tag: awsTag, body: `{"Tags":[%t]}`,
			list: map[string]string{"ListFirewallDomainLists": `{"FirewallDomainLists":[{"Id":"rslvr-fdl-0123456789abcdef","Name":"blocked","Arn":"arn:aws:route53resolver` + scoped + `firewall-domain-list/rslvr-fdl-0123456789abcdef"}]}`,
				"GetFirewallDomainList": `{"FirewallDomainList":{"Id":"rslvr-fdl-0123456789abcdef","Name":"blocked","Arn":"arn:aws:route53resolver` + scoped + `firewall-domain-list/rslvr-fdl-0123456789abcdef","Status":"COMPLETE","DomainCount":2}}`}},
		{kind: "aws_route53_resolver_firewall_rule_group", id: "rslvr-frg-0123456789abcdef", tags: "ListTagsForResource arn:aws:route53resolver" + scoped + "firewall-rule-group/rslvr-frg-0123456789abcdef", tag: awsTag, body: `{"Tags":[%t]}`,
			list: map[string]string{"ListFirewallRuleGroups": `{"FirewallRuleGroups":[{"Id":"rslvr-frg-0123456789abcdef","Name":"edge","OwnerId":"123456789012","ShareStatus":"NOT_SHARED"}]}`,
				"GetFirewallRuleGroup": `{"FirewallRuleGroup":{"Id":"rslvr-frg-0123456789abcdef","Status":"COMPLETE","RuleCount":1}}`}},
		{kind: "aws_route53_resolver_query_log_config", id: "rqlc-0123456789abcdef", tags: "ListTagsForResource arn:aws:route53resolver" + scoped + "resolver-query-log-config/rqlc-0123456789abcdef", tag: awsTag, body: `{"Tags":[%t]}`,
			list: map[string]string{"ListResolverQueryLogConfigs": `{"ResolverQueryLogConfigs":[{"Id":"rqlc-0123456789abcdef","OwnerId":"123456789012","Status":"CREATED","ShareStatus":"NOT_SHARED","Name":"queries","DestinationArn":"arn:aws:s3:::logs"}]}`}},
		{kind: "aws_db_proxy", id: "edge", tags: "ListTagsForResource arn:aws:rds" + scoped + "db-proxy:prx-0a1b", tag: xmlTag, body: query("ListTagsForResource", `<TagList>%t</TagList>`),
			list: map[string]string{"DescribeDBProxies": query("DescribeDBProxies", `<DBProxies><member><DBProxyName>edge</DBProxyName><DBProxyArn>arn:aws:rds`+scoped+`db-proxy:prx-0a1b</DBProxyArn><Status>available</Status><EngineFamily>MYSQL</EngineFamily></member></DBProxies>`)}},
		{kind: "aws_db_proxy_endpoint", id: "edge/read", tags: "ListTagsForResource arn:aws:rds" + scoped + "db-proxy-endpoint:prx-endpoint-0a1b", tag: xmlTag, body: query("ListTagsForResource", `<TagList>%t</TagList>`),
			list: map[string]string{"DescribeDBProxyEndpoints": query("DescribeDBProxyEndpoints", `<DBProxyEndpoints><member><DBProxyEndpointName>read</DBProxyEndpointName><DBProxyName>edge</DBProxyName><DBProxyEndpointArn>arn:aws:rds`+scoped+`db-proxy-endpoint:prx-endpoint-0a1b</DBProxyEndpointArn><Status>available</Status><IsDefault>false</IsDefault><TargetRole>READ_ONLY</TargetRole></member></DBProxyEndpoints>`)}},
		{kind: "aws_dms_replication_subnet_group", id: "private", unowned: true, tags: "ListTagsForResource arn:aws:dms" + scoped + "subgrp:private", tag: awsTag, body: `{"TagList":[%t]}`,
			list: map[string]string{"DescribeReplicationSubnetGroups": `{"ReplicationSubnetGroups":[{"ReplicationSubnetGroupIdentifier":"private","SubnetGroupStatus":"Complete"}]}`}},
		{kind: "aws_sfn_state_machine", id: "arn:aws:states" + scoped + "stateMachine:orders", tags: "ListTagsForResource arn:aws:states" + scoped + "stateMachine:orders", tag: ecsTag, body: `{"tags":[%t]}`,
			list: map[string]string{"ListStateMachines": `{"stateMachines":[{"stateMachineArn":"arn:aws:states` + scoped + `stateMachine:orders","name":"orders","type":"STANDARD","creationDate":1700000000}]}`,
				"DescribeStateMachine": `{"stateMachineArn":"arn:aws:states` + scoped + `stateMachine:orders","name":"orders","status":"ACTIVE","type":"STANDARD","roleArn":"arn:aws:iam::123456789012:role/orders","creationDate":1700000000}`}},
	}
}

// tagRequest names a request by its operation, and the object whose tags it
// asks for, or by its path.
func tagRequest(t *testing.T, r *http.Request) string {
	t.Helper()
	name := r.URL.Path
	if name == "" {
		name = "/"
	}
	if r.URL.Query().Has("tagging") {
		return "/logs?tagging="
	}
	if strings.HasPrefix(name, "/logs") && r.Method != http.MethodGet {
		t.Fatalf("unexpected %s", r.Method)
	}
	if r.Body == nil || r.Method != http.MethodPost {
		return strings.TrimSuffix(name, "/") + map[bool]string{true: "/"}[name == "/"]
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	if _, operation, ok := strings.Cut(r.Header.Get("X-Amz-Target"), "."); ok {
		var in struct {
			ResourceARN string
			Include     []string `json:"include"`
		}
		if err := json.Unmarshal(body, &in); err != nil {
			t.Fatal(err)
		}
		if slices.Contains(in.Include, "TAGS") {
			operation += " TAGS"
		}
		return strings.TrimSpace(operation + " " + in.ResourceARN)
	}
	if name != "/" {
		return name // The operation of a REST API.
	}
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	if resource := r.Form.Get("ResourceName"); resource != "" {
		return r.Form.Get("Action") + " " + resource
	}
	return r.Form.Get("Action")
}

func stackMember(kind, id, status string) string {
	return "<member><ResourceType>" + kind + "</ResourceType><PhysicalResourceId>" + id + "</PhysicalResourceId><ResourceStatus>" + status + "</ResourceStatus></member>"
}

// One stack with a resource that no test scans, and a deleted one.
var unrelatedStack = stackAnswers(stackMember("AWS::S3::Bucket", "other", "CREATE_COMPLETE"))

func stackAnswers(resources string) map[string]string {
	return map[string]string{
		"ListStacks": `<ListStacksResponse><ListStacksResult><StackSummaries><member><StackId>arn:aws:cloudformation:us-east-1:123456789012:stack/app/1</StackId><StackStatus>UPDATE_COMPLETE</StackStatus></member>
			<member><StackId>arn:aws:cloudformation:us-east-1:123456789012:stack/old/1</StackId><StackStatus>DELETE_COMPLETE</StackStatus></member></StackSummaries></ListStacksResult></ListStacksResponse>`,
		"ListStackResources": `<ListStackResourcesResponse><ListStackResourcesResult><StackResourceSummaries>` + resources + `</StackResourceSummaries></ListStackResourcesResult></ListStackResourcesResponse>`,
	}
}

func (v tagRead) scan(t *testing.T, enrich inventoryRead, answer func() (*http.Response, error)) (inventory.Collection, bool) {
	t.Helper()
	read := false
	c := computeFixtureWithEnrichment(t, v.kind, enrich, func(r *http.Request) (*http.Response, error) {
		name := tagRequest(t, r)
		if name == v.tags {
			read = true
			return answer()
		}
		if body, ok := v.list[name]; ok {
			return discoveryXML(200, body)
		}
		if body, ok := unrelatedStack[name]; ok {
			return discoveryXML(200, body)
		}
		t.Fatalf("unexpected request %q", name)
		return nil, nil
	})
	return c, read
}

func TestInventoryTags(t *testing.T) {
	covered := map[string]bool{}
	for _, v := range tagReads() {
		covered[v.kind] = true
		respond := func(tag string) func() (*http.Response, error) {
			return func() (*http.Response, error) { return discoveryXML(200, strings.Replace(v.body, "%t", tag, 1)) }
		}
		t.Run(v.kind, func(t *testing.T) {
			// Without the flag there is no request and no claim about tags.
			c, read := v.scan(t, nil, respond("")) //nolint:bodyclose // The SDK closes the body.
			want := inventory.Resource{Ownership: "account", Evidence: []string{"caller-account"}}
			if v.unowned {
				want = inventory.Resource{Ownership: "unknown"}
			}
			if read || c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != v.id || c.Resources[0].Ownership != want.Ownership || !slices.Equal(c.Resources[0].Evidence, want.Evidence) {
				t.Fatalf("plain scan: read tags %t, %+v", read, c)
			}
			for _, tc := range []struct {
				key, ownership string
				evidence       []string
			}{
				{"", "account", []string{"caller-account", inventory.StacksInspected, inventory.TagsInspected}},
				{"team", "account", []string{"caller-account", inventory.StacksInspected, inventory.TagsInspected}},
				{"managed-by", "account", []string{"caller-account", inventory.StacksInspected}},
				{"aws:cloudformation:stack-id", "external", []string{"cloudformation-stack-tag"}},
				{"services.k8s.aws/namespace", "external", []string{"kubernetes-controller-tag"}},
			} {
				tag := ""
				if tc.key != "" {
					tag = strings.Replace(v.tag, "%k", tc.key, 1)
				}
				c, read := v.scan(t, inventoryManagers(), respond(tag)) //nolint:bodyclose // The SDK closes the body.
				if !read || c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != tc.ownership || !slices.Equal(c.Resources[0].Evidence, tc.evidence) {
					t.Fatalf("tag %q: %+v", tc.key, c)
				}
				if raw, err := json.Marshal(c); err != nil || strings.Contains(string(raw), "private-response") || tc.key != "" && strings.Contains(string(raw), tc.key) {
					t.Fatalf("exported a tag: %s, %v", raw, err)
				}
			}
			// A successful response without the list is not an empty list.
			bare := strings.NewReplacer(`,"tags":[%t]`, "", `"tags":[%t]`, "", `,"tags":{%t}`, "", `"TagList":[%t]`, "", `"Tags":[%t]`, "", `"Tags":{%t}`, "", `<TagSet>%t</TagSet>`, "", `<TagList>%t</TagList>`, "").Replace(v.body)
			c, read = v.scan(t, inventoryManagers(), func() (*http.Response, error) { return discoveryXML(200, bare) })
			if bare == v.body || !read || c.Status != inventory.Incomplete || slices.Contains(c.Resources[0].Evidence, inventory.TagsInspected) {
				t.Fatalf("a missing list proved that there are no tags: %+v", c)
			}
			for _, code := range []string{"AccessDenied", "ThrottlingException"} {
				c, read := v.scan(t, inventoryManagers(), func() (*http.Response, error) {
					res, err := discoveryXML(400, `<ErrorResponse><Error><Code>`+code+`</Code><Message>no</Message></Error><Code>`+code+`</Code></ErrorResponse>`)
					if strings.HasPrefix(v.body, "{") {
						res, err = discoveryXML(400, `{"__type":"`+code+`","message":"no"}`)
					}
					res.Header.Set("X-Amzn-Errortype", code)
					return res, err
				})
				if !read || c.Status == inventory.Complete || len(c.Resources) != 1 || slices.Contains(c.Resources[0].Evidence, inventory.TagsInspected) {
					t.Fatalf("%s: %+v", code, c)
				}
			}
		})
	}
	for _, kind := range inventory.Kinds() {
		canImport, canMove := adoption.ProposalEligibility(kind)
		if (inventoryTagReads[kind] != nil) != covered[kind] || covered[kind] && !canImport && !canMove {
			t.Errorf("%s: test the tag read, and read tags only for proposals", kind)
		}
	}
}

// An object in deletion, or one whose status is missing, keeps no owner.
func TestInventoryTagStatus(t *testing.T) {
	for _, tc := range []struct {
		kind, answer, old, new, status string
	}{
		{"aws_sfn_state_machine", "DescribeStateMachine", `"status":"ACTIVE"`, `"status":"DELETING"`, inventory.Complete},
		{"aws_sfn_state_machine", "DescribeStateMachine", `"status":"ACTIVE",`, "", inventory.Complete},
		{"aws_sfn_state_machine", "DescribeStateMachine", ":orders", ":other", inventory.Incomplete},
		{"aws_dms_replication_subnet_group", "DescribeReplicationSubnetGroups", "Complete", "Modifying", inventory.Complete},
		{"aws_dms_replication_subnet_group", "DescribeReplicationSubnetGroups", `,"SubnetGroupStatus":"Complete"`, "", inventory.Complete},
		{"aws_db_proxy_endpoint", "DescribeDBProxyEndpoints", "<IsDefault>false</IsDefault>", "", inventory.Incomplete},
	} {
		for _, v := range tagReads() {
			if v.kind != tc.kind {
				continue
			}
			v.list = maps.Clone(v.list)
			body := strings.Replace(v.list[tc.answer], tc.old, tc.new, 1)
			if body == v.list[tc.answer] {
				t.Fatalf("%s: nothing changed", tc.kind)
			}
			v.list[tc.answer] = body
			c, read := v.scan(t, inventoryManagers(), func() (*http.Response, error) { return discoveryXML(200, strings.Replace(v.body, "%t", "", 1)) })
			if read || c.Status != tc.status || len(c.Resources) != 1 || slices.Contains(c.Resources[0].Evidence, inventory.TagsInspected) || tc.status == inventory.Complete && c.Resources[0].Ownership != "unknown" {
				t.Errorf("%s with %q: read tags %t, %+v", tc.kind, tc.new, read, c)
			}
		}
	}
}

func TestInventoryBucketWithoutTags(t *testing.T) {
	c, _ := tagReads()[0].scan(t, inventoryManagers(), func() (*http.Response, error) {
		return discoveryXML(404, `<Error><Code>NoSuchTagSet</Code></Error>`)
	})
	if c.Status != inventory.Complete || !slices.Contains(c.Resources[0].Evidence, inventory.TagsInspected) {
		t.Fatalf("an untagged bucket is not a failure: %+v", c)
	}
}

// Later pages can name the manager, and a repeated token hides them.
func TestInventoryTagPages(t *testing.T) {
	for _, v := range tagReads() {
		if v.kind != "aws_backup_vault" {
			continue
		}
		for last, want := range map[string]string{
			`{"Tags":{"aws:cloudformation:stack-name":"app"}}`: inventory.Complete,
			`{"Tags":{},"NextToken":"more"}`:                   inventory.Incomplete,
		} {
			page := 0
			c, _ := v.scan(t, inventoryManagers(), func() (*http.Response, error) {
				page++
				if page == 1 {
					return discoveryXML(200, `{"Tags":{"team":"data"},"NextToken":"more"}`)
				}
				return discoveryXML(200, last)
			})
			if c.Status != want || page != 2 || (c.Resources[0].Ownership == "external") != (want == inventory.Complete) {
				t.Fatalf("%s after %d pages: %+v", last, page, c)
			}
		}
	}
}

// A list without an owner leaves the proof to the ARN in the detail.
func TestInventoryTagOwners(t *testing.T) {
	covered := 0
	for _, v := range tagReads() {
		if !strings.HasPrefix(v.kind, "aws_eks_") {
			continue
		}
		covered++
		for name, edit := range map[string][2]string{
			"another account":   {":123456789012:", ":210987654321:"},
			"another region":    {":us-east-1:", ":us-west-2:"},
			"another partition": {"arn:aws:", "arn:aws-cn:"},
			"another cluster":   {"/dev/", "/prod/"},
			"no generated part": {"/11111111-2222-4333-8444-555555555555", "/"},
			"no ARN":            {`Arn":"arn`, `Other":"arn`},
		} {
			body := strings.Replace(v.body, edit[0], edit[1], 1)
			if body == v.body {
				t.Fatalf("%s: no %s", v.kind, edit[0])
			}
			c, _ := v.scan(t, inventoryManagers(), func() (*http.Response, error) { return discoveryXML(200, strings.Replace(body, "%t", "", 1)) })
			if c.Status != inventory.Incomplete || len(c.Resources) != 1 || slices.Contains(c.Resources[0].Evidence, inventory.TagsInspected) || c.Resources[0].Ownership != "unknown" {
				t.Errorf("%s, %s: %+v", v.kind, name, c)
			}
		}
	}
	if covered != 2 {
		t.Fatal(covered)
	}
}

func TestInventoryTagsScope(t *testing.T) {
	if _, err := InventoryWithManagers(t.Context(), "", "global", []string{"aws_iam_role"}, inventory.Version); err == nil || !strings.Contains(err.Error(), "--inspect-managers") {
		t.Fatal(err)
	}
}

// ECS still describes a cluster or capacity provider after its deletion, but
// the Terraform provider does not find it. EKS deletes in the background.
func TestInventoryInactive(t *testing.T) {
	covered := 0
	for _, v := range tagReads() {
		eks := strings.HasPrefix(v.kind, "aws_eks_")
		if v.kind != "aws_ecs_cluster" && v.kind != "aws_ecs_capacity_provider" && !eks {
			continue
		}
		covered++
		states := []string{`"INACTIVE"`}
		if eks {
			states = []string{`"DELETING"`}
		}
		if v.kind == "aws_ecs_capacity_provider" {
			states = append(states, `"ACTIVE","updateStatus":"DELETE_IN_PROGRESS"`)
		}
		for _, state := range states {
			c, _ := v.scan(t, inventoryManagers(), func() (*http.Response, error) {
				return discoveryXML(200, strings.NewReplacer("%t", "", `"ACTIVE"`, state).Replace(v.body))
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != "unknown" {
				t.Fatalf("%s: %+v", state, c)
			}
		}
	}
	if covered != 4 {
		t.Fatal(covered)
	}
}

// A tag without a key, or two values for one key, can hide a manager.
func TestInventoryDamagedTags(t *testing.T) {
	const helm, terraform = `{"Key":"managed-by","Value":"helm"}`, `{"Key":"managed-by","Value":"terraform"}`
	for tags, want := range map[string]string{
		`{"Value":"x"}`: "", `{"Key":"","Value":"x"}`: "", `{"Key":"team","Value":"a"},{"Key":"team","Value":"b"}`: "",
		terraform + "," + helm: "", helm + "," + terraform: "external",
		`{"Value":"x"},{"Key":"aws:cloudformation:stack-id","Value":"x"}`: "external",
		`{"Key":"team","Value":"a"}`:                                      inventory.TagsInspected,
	} {
		check := func(name string, r inventory.Resource) {
			t.Helper()
			if (r.Ownership == "external") != (want == "external") || slices.Contains(r.Evidence, inventory.TagsInspected) != (want == inventory.TagsInspected) {
				t.Errorf("%s with %s: %+v", name, tags, r)
			}
		}
		for _, v := range tagReads() {
			if v.kind == "aws_scheduler_schedule_group" {
				c, _ := v.scan(t, inventoryManagers(), func() (*http.Response, error) {
					return discoveryXML(200, strings.Replace(v.body, "%t", tags, 1))
				})
				check(v.kind, c.Resources[0])
			}
		}
		c := computeFixtureWithEnrichment(t, "aws_secretsmanager_secret", nil, func(*http.Request) (*http.Response, error) {
			return discoveryXML(200, strings.Replace(replicaList, "%t", tags, 1))
		})
		check(c.Type, c.Resources[0])
	}
}

const (
	replicaARN  = "arn:aws:secretsmanager:us-east-1:123456789012:secret:app-Ab12Cd"
	replicaList = `{"SecretList":[{"ARN":"` + replicaARN + `","Name":"app","Tags":[%t]}]}`
)

// Only DescribeSecret tells that another account owns the primary of a secret.
// It is also newer than the list, so it can veto what the list allowed.
func TestInventorySecretDetails(t *testing.T) {
	tagged := func(rest string) string { return `{"ARN":"` + replicaARN + `"` + rest + `}` }
	for name, tc := range map[string]struct{ body, status, ownership string }{
		"own":            {tagged(`,"Tags":[]`), inventory.Complete, "account"},
		"own region":     {tagged(`,"Tags":[],"PrimaryRegion":"us-east-1"`), inventory.Complete, "account"},
		"deleted":        {tagged(`,"Tags":[],"DeletedDate":1800000000`), inventory.Complete, "unknown"},
		"service":        {tagged(`,"Tags":[],"OwningService":"rds"`), inventory.Complete, "external"},
		"other region":   {tagged(`,"Tags":[],"PrimaryRegion":"us-west-2"`), inventory.Complete, "external"},
		"controller tag": {tagged(`,"Tags":[{"Key":"aws:cloudformation:stack-id","Value":"x"}]`), inventory.Complete, "external"},
		"no tag list":    {tagged(""), inventory.Complete, "account"},
		"unknown tag":    {tagged(`,"Tags":[{"Key":"managed-by","Value":"platform-team"}]`), inventory.Complete, "account"},
		"replica":        {`{"ARN":"` + replicaARN + `","CrossAccountPrimary":{"PrimaryArn":"arn:aws:secretsmanager:us-east-1:222222222222:secret:app-Ab12Cd"}}`, inventory.Complete, "external"},
		"bare replica":   {`{"ARN":"` + replicaARN + `","CrossAccountPrimary":{}}`, inventory.Complete, "external"},
		"another one":    {`{"ARN":"` + replicaARN + `x"}`, inventory.Incomplete, "account"},
		"without ARN":    {`{}`, inventory.Incomplete, "account"},
		"access denied":  {"", inventory.Incomplete, "account"},
	} {
		c := computeFixtureWithEnrichment(t, "aws_secretsmanager_secret", inventoryManagers(), func(r *http.Request) (*http.Response, error) {
			switch action := tagRequest(t, r); action {
			case "ListSecrets":
				return discoveryXML(200, strings.Replace(replicaList, "%t", "", 1))
			case "DescribeSecret":
				if tc.body == "" {
					return discoveryXML(400, `{"__type":"AccessDeniedException","message":"no"}`)
				}
				return discoveryXML(200, tc.body)
			default:
				return discoveryXML(200, unrelatedStack[action])
			}
		})
		if (c.Status == inventory.Complete) != (tc.status == inventory.Complete) || len(c.Resources) != 1 || c.Resources[0].Ownership != tc.ownership ||
			slices.Contains(c.Resources[0].Evidence, inventory.StacksInspected) != (tc.status == inventory.Complete && tc.ownership == "account") {
			t.Errorf("%s: %+v", name, c)
		}
		if slices.Contains(c.Resources[0].Evidence, inventory.TagsInspected) != (strings.HasPrefix(name, "own") || c.Status != inventory.Complete) {
			t.Errorf("%s: %+v", name, c)
		}
	}
}
