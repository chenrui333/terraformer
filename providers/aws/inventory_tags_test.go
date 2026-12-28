// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"io"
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
				"ListRules": `{"Rules":[{"Name":"nightly","EventBusName":"orders","Arn":"arn:aws:events` + scoped + `rule/orders/nightly","State":"ENABLED","ScheduleExpression":"rate(1 day)"}]}`}},
		{kind: "aws_scheduler_schedule_group", id: "reports", tags: "/tags/arn:aws:scheduler" + scoped + "schedule-group/reports", tag: awsTag, body: `{"Tags":[%t]}`,
			list: map[string]string{"/schedule-groups": `{"ScheduleGroups":[{"Name":"reports","State":"ACTIVE","Arn":"arn:aws:scheduler` + scoped + `schedule-group/reports"}]}`}},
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
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	if err := r.ParseForm(); err != nil {
		t.Fatal(err)
	}
	if resource := r.Form.Get("ResourceName"); resource != "" {
		return r.Form.Get("Action") + " " + resource
	}
	return r.Form.Get("Action")
}

// One stack with a resource that no test scans, and a deleted one.
var unrelatedStack = stackAnswers(`<member><PhysicalResourceId>other</PhysicalResourceId><ResourceStatus>CREATE_COMPLETE</ResourceStatus></member>`)

func stackAnswers(resources string) map[string]string {
	return map[string]string{
		"ListStacks": `<ListStacksResponse><ListStacksResult><StackSummaries><member><StackId>app</StackId><StackStatus>UPDATE_COMPLETE</StackStatus></member>
			<member><StackId>old</StackId><StackStatus>DELETE_COMPLETE</StackStatus></member></StackSummaries></ListStacksResult></ListStacksResponse>`,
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
			bare := strings.NewReplacer(`,"tags":[%t]`, "", `"Tags":[%t]`, "", `"Tags":{%t}`, "", `<TagSet>%t</TagSet>`, "", `<TagList>%t</TagList>`, "").Replace(v.body)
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

func TestInventoryTagsScope(t *testing.T) {
	if _, err := InventoryWithManagers(t.Context(), "", "global", []string{"aws_iam_role"}, inventory.Version); err == nil || !strings.Contains(err.Error(), "--inspect-managers") {
		t.Fatal(err)
	}
}

// ECS still describes a cluster after its deletion, but the provider does not
// find it.
func TestInventoryInactiveCluster(t *testing.T) {
	for _, v := range tagReads() {
		if v.kind != "aws_ecs_cluster" {
			continue
		}
		c, _ := v.scan(t, inventoryManagers(), func() (*http.Response, error) {
			return discoveryXML(200, strings.NewReplacer("%t", "", `"ACTIVE"`, `"INACTIVE"`).Replace(v.body))
		})
		if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != "unknown" {
			t.Fatalf("%+v", c)
		}
	}
}
