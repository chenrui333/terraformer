// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
)

func sqsDiscoveryResponse(status int, body string) (*http.Response, error) {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/x-amz-json-1.0"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

func TestSqsDiscoveryPaginatesAndSkipsDeletedQueues(t *testing.T) {
	t.Setenv("SQS_PREFIX", "team-")
	const base = "https://sqs.us-east-1.amazonaws.com/123456789012/team-"
	lists := 0
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		var input struct {
			MaxResults      int
			QueueNamePrefix string
			NextToken       string
			QueueURL        string
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		switch r.Header.Get("X-Amz-Target") {
		case "AmazonSQS.ListQueues":
			lists++
			if input.MaxResults < 1 || input.MaxResults > 1000 || input.QueueNamePrefix != "team-" {
				t.Fatalf("invalid ListQueues request: %+v", input)
			}
			if lists == 1 && input.NextToken == "" {
				return sqsDiscoveryResponse(200, `{"QueueUrls":["`+base+`first"],"NextToken":"second"}`)
			}
			if lists == 2 && input.NextToken == "second" {
				return sqsDiscoveryResponse(200, `{"QueueUrls":["`+base+`gone","`+base+`live"]}`)
			}
		case "AmazonSQS.GetQueueAttributes":
			switch input.QueueURL {
			case base + "first":
				return sqsDiscoveryResponse(200, `{"Attributes":{}}`)
			case base + "gone":
				return sqsDiscoveryResponse(400, `{"__type":"QueueDoesNotExist","message":"deleted"}`)
			case base + "live":
				return sqsDiscoveryResponse(200, `{"Attributes":{"RedriveAllowPolicy":"{\"redrivePermission\":\"denyAll\"}"}}`)
			}
		}
		t.Fatalf("unexpected SQS request: %+v", input)
		return nil, nil
	})
	g := &SqsGenerator{AWSService: service}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 3 || g.Resources[0].InstanceState.ID != base+"first" ||
		g.Resources[1].InstanceState.ID != base+"live" || g.Resources[1].InstanceInfo.Type != "aws_sqs_queue" ||
		g.Resources[2].InstanceInfo.Type != "aws_sqs_queue_redrive_allow_policy" || g.Resources[2].InstanceState.Attributes["queue_url"] != base+"live" {
		t.Fatalf("expected first and live queues plus live redrive allow policy, got %#v", g.Resources)
	}
}

func TestSqsDiscoveryRejectsPartialInventory(t *testing.T) {
	const url = "https://sqs.us-east-1.amazonaws.com/123456789012/orders"
	for _, tc := range []struct{ name, operation, code, message string }{
		{"page denied", "ListQueues", "AccessDenied", "not authorized"},
		{"page unavailable", "ListQueues", "InvalidAction", "Unavailable Operation"},
		{"attribute denied", "GetQueueAttributes", "AccessDenied", "not authorized"},
		{"attribute unavailable", "GetQueueAttributes", "InvalidAction", "Unavailable Operation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listed := false
			service := discoveryService(func(r *http.Request) (*http.Response, error) {
				target := r.Header.Get("X-Amz-Target")
				if target == "AmazonSQS.ListQueues" && !listed {
					listed = true
					return sqsDiscoveryResponse(200, `{"QueueUrls":["`+url+`"],"NextToken":"next"}`)
				}
				if target == "AmazonSQS."+tc.operation {
					return sqsDiscoveryResponse(400, `{"__type":"`+tc.code+`","message":"`+tc.message+`"}`)
				}
				if target == "AmazonSQS.GetQueueAttributes" {
					return sqsDiscoveryResponse(200, `{"Attributes":{}}`)
				}
				t.Fatalf("unexpected request: %s", target)
				return nil, nil
			})
			g := &SqsGenerator{AWSService: service}
			err := (&AwsFacade{service: g}).InitResources()
			var apiErr smithy.APIError
			if !errors.As(err, &apiErr) || apiErr.ErrorCode() != tc.code || !strings.Contains(err.Error(), tc.operation) ||
				(tc.operation == "GetQueueAttributes" && !strings.Contains(err.Error(), url)) {
				t.Fatalf("expected %s error from %s, got %v", tc.code, tc.operation, err)
			}
			if len(g.Resources) != 0 {
				t.Fatalf("partial discovery retained resources: %#v", g.Resources)
			}
		})
	}
}

func TestSqsDiscoveryRejectsTokenCycles(t *testing.T) {
	tokens := []string{"one", "two", "one"}
	service := discoveryService(func(*http.Request) (*http.Response, error) {
		if len(tokens) == 0 {
			t.Fatal("continued after repeated token")
		}
		token := tokens[0]
		tokens = tokens[1:]
		return sqsDiscoveryResponse(200, `{"NextToken":"`+token+`"}`)
	})
	err := (&SqsGenerator{AWSService: service}).InitResources()
	if err == nil || !strings.Contains(err.Error(), "ListQueues: repeated") {
		t.Fatalf("expected ListQueues cycle error, got %v", err)
	}
}

func TestSqsPostConvertHookMovesSplitAttributesOutOfQueue(t *testing.T) {
	queueURL := "https://sqs.us-east-1.amazonaws.com/123456789012/orders"
	queue := terraformutils.NewSimpleResource(queueURL, "orders", "aws_sqs_queue", "aws", sqsAllowEmptyValues)
	queue.Item = map[string]interface{}{
		"policy":                     "{\"Version\":\"2012-10-17\"}",
		"redrive_policy":             "{\"deadLetterTargetArn\":\"arn:aws:sqs:us-east-1:123456789012:orders-dlq\",\"maxReceiveCount\":5}",
		"redrive_allow_policy":       "{\"redrivePermission\":\"allowAll\"}",
		"visibility_timeout_seconds": 30,
	}

	queuePolicy := terraformutils.NewResource(
		queueURL,
		"orders",
		"aws_sqs_queue_policy",
		"aws",
		map[string]string{"queue_url": queueURL, "policy": "{\"Version\":\"2012-10-17\"}"},
		sqsAllowEmptyValues,
		map[string]interface{}{},
	)
	queuePolicy.Item = map[string]interface{}{"queue_url": queueURL, "policy": "{\"Version\":\"2012-10-17\"}"}

	redrivePolicy := terraformutils.NewResource(
		queueURL,
		"orders",
		"aws_sqs_queue_redrive_policy",
		"aws",
		map[string]string{"queue_url": queueURL, "redrive_policy": "{\"deadLetterTargetArn\":\"arn:aws:sqs:us-east-1:123456789012:orders-dlq\",\"maxReceiveCount\":5}"},
		sqsAllowEmptyValues,
		map[string]interface{}{},
	)
	redrivePolicy.Item = map[string]interface{}{"queue_url": queueURL, "redrive_policy": "{\"deadLetterTargetArn\":\"arn:aws:sqs:us-east-1:123456789012:orders-dlq\",\"maxReceiveCount\":5}"}

	redriveAllowPolicy := terraformutils.NewResource(
		queueURL,
		"orders",
		"aws_sqs_queue_redrive_allow_policy",
		"aws",
		map[string]string{"queue_url": queueURL, "redrive_allow_policy": "{\"redrivePermission\":\"allowAll\"}"},
		sqsAllowEmptyValues,
		map[string]interface{}{},
	)
	redriveAllowPolicy.Item = map[string]interface{}{"queue_url": queueURL, "redrive_allow_policy": "{\"redrivePermission\":\"allowAll\"}"}

	g := SqsGenerator{}
	g.Resources = []terraformutils.Resource{queue, queuePolicy, redrivePolicy, redriveAllowPolicy}

	if err := g.PostConvertHook(); err != nil {
		t.Fatalf("PostConvertHook() error = %v", err)
	}

	for _, key := range []string{"policy", "redrive_policy", "redrive_allow_policy"} {
		if _, ok := g.Resources[0].Item[key]; ok {
			t.Fatalf("queue inline %s should be removed when split resource exists", key)
		}
	}
	if _, ok := g.Resources[0].Item["visibility_timeout_seconds"]; !ok {
		t.Fatal("unrelated queue attributes should be preserved")
	}

	assertSqsHeredoc(t, g.Resources[1].Item["policy"])
	assertSqsHeredoc(t, g.Resources[2].Item["redrive_policy"])
	assertSqsHeredoc(t, g.Resources[3].Item["redrive_allow_policy"])
}

func TestSqsPostConvertHookKeepsInlinePolicyWithoutSplitResource(t *testing.T) {
	queueURL := "https://sqs.us-east-1.amazonaws.com/123456789012/orders"
	queue := terraformutils.NewSimpleResource(queueURL, "orders", "aws_sqs_queue", "aws", sqsAllowEmptyValues)
	queue.Item = map[string]interface{}{"policy": "{\"Version\":\"2012-10-17\"}"}

	g := SqsGenerator{}
	g.Resources = []terraformutils.Resource{queue}

	if err := g.PostConvertHook(); err != nil {
		t.Fatalf("PostConvertHook() error = %v", err)
	}

	assertSqsHeredoc(t, g.Resources[0].Item["policy"])
}

func TestSqsQueueAttributeConfigured(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "empty", value: "", want: false},
		{name: "json object", value: "{}", want: true},
		{name: "json policy", value: "{\"Version\":\"2012-10-17\"}", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sqsQueueAttributeConfigured(tt.value); got != tt.want {
				t.Fatalf("sqsQueueAttributeConfigured(%q) = %t, want %t", tt.value, got, tt.want)
			}
		})
	}
}

func TestSqsFilterGatesQueueAndChildDiscovery(t *testing.T) {
	queueURL := "https://sqs.us-east-1.amazonaws.com/123456789012/orders"
	otherURL := "https://sqs.us-east-1.amazonaws.com/123456789012/other"
	queue := newSqsQueueResource(queueURL, "orders")
	otherQueue := newSqsQueueResource(otherURL, "other")

	tests := []struct {
		name           string
		filters        []terraformutils.ResourceFilter
		appendQueue    bool
		appendOther    bool
		loadQueueChild bool
		loadOtherChild bool
	}{
		{
			name:           "no filters imports queue and children",
			appendQueue:    true,
			appendOther:    true,
			loadQueueChild: true,
			loadOtherChild: true,
		},
		{
			name: "typed queue id filter limits queue and children",
			filters: []terraformutils.ResourceFilter{
				{ServiceName: "sqs_queue", FieldPath: "id", AcceptableValues: []string{queueURL}},
			},
			appendQueue:    true,
			loadQueueChild: true,
		},
		{
			name: "typed child id filter does not import parent queues",
			filters: []terraformutils.ResourceFilter{
				{ServiceName: "sqs_queue_policy", FieldPath: "id", AcceptableValues: []string{queueURL}},
			},
			loadQueueChild: true,
		},
		{
			name: "untyped id filter limits all same-id resources",
			filters: []terraformutils.ResourceFilter{
				{FieldPath: "id", AcceptableValues: []string{queueURL}},
			},
			appendQueue:    true,
			loadQueueChild: true,
		},
		{
			name: "typed non-id queue filter does not pre-load children",
			filters: []terraformutils.ResourceFilter{
				{ServiceName: "sqs_queue", FieldPath: "tags.env", AcceptableValues: []string{"prod"}},
			},
			appendQueue: true,
			appendOther: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := SqsGenerator{}
			g.Filter = tt.filters
			if got := g.shouldAppendQueueResource(queue); got != tt.appendQueue {
				t.Fatalf("shouldAppendQueueResource(queue) = %t, want %t", got, tt.appendQueue)
			}
			if got := g.shouldAppendQueueResource(otherQueue); got != tt.appendOther {
				t.Fatalf("shouldAppendQueueResource(other) = %t, want %t", got, tt.appendOther)
			}
			if got := g.shouldLoadQueueAttributeResources(queue); got != tt.loadQueueChild {
				t.Fatalf("shouldLoadQueueAttributeResources(queue) = %t, want %t", got, tt.loadQueueChild)
			}
			if got := g.shouldLoadQueueAttributeResources(otherQueue); got != tt.loadOtherChild {
				t.Fatalf("shouldLoadQueueAttributeResources(other) = %t, want %t", got, tt.loadOtherChild)
			}
		})
	}
}

func TestSqsFilterGatesSplitAttributeAppend(t *testing.T) {
	queueURL := "https://sqs.us-east-1.amazonaws.com/123456789012/orders"
	policyResource := sqsQueueAttributeResources[0]
	redrivePolicyResource := sqsQueueAttributeResources[1]
	redriveAllowPolicyResource := sqsQueueAttributeResources[2]
	policy := newSqsQueueAttributeResource(queueURL, "orders", "{\"Version\":\"2012-10-17\"}", policyResource)
	redrivePolicy := newSqsQueueAttributeResource(queueURL, "orders", "{\"maxReceiveCount\":5}", redrivePolicyResource)
	redriveAllowPolicy := newSqsQueueAttributeResource(queueURL, "orders", "{\"redrivePermission\":\"allowAll\"}", redriveAllowPolicyResource)

	tests := []struct {
		name                string
		filters             []terraformutils.ResourceFilter
		appendPolicy        bool
		appendRedrivePolicy bool
		appendAllowPolicy   bool
	}{
		{
			name:                "no typed child filter appends all configured split resources",
			appendPolicy:        true,
			appendRedrivePolicy: true,
			appendAllowPolicy:   true,
		},
		{
			name: "typed redrive policy id filter only appends redrive policy",
			filters: []terraformutils.ResourceFilter{
				{ServiceName: "sqs_queue_redrive_policy", FieldPath: "id", AcceptableValues: []string{queueURL}},
			},
			appendRedrivePolicy: true,
		},
		{
			name: "typed policy and allow policy filters append only requested siblings",
			filters: []terraformutils.ResourceFilter{
				{ServiceName: "sqs_queue_policy", FieldPath: "id", AcceptableValues: []string{queueURL}},
				{ServiceName: "sqs_queue_redrive_allow_policy", FieldPath: "id", AcceptableValues: []string{queueURL}},
			},
			appendPolicy:      true,
			appendAllowPolicy: true,
		},
		{
			name: "typed child non-id filter checks the candidate resource",
			filters: []terraformutils.ResourceFilter{
				{ServiceName: "sqs_queue_redrive_allow_policy", FieldPath: "redrive_allow_policy", AcceptableValues: []string{"{\"redrivePermission\":\"allowAll\"}"}},
			},
			appendAllowPolicy: true,
		},
		{
			name: "typed child id filter with different queue skips all siblings",
			filters: []terraformutils.ResourceFilter{
				{ServiceName: "sqs_queue_redrive_policy", FieldPath: "id", AcceptableValues: []string{"https://sqs.us-east-1.amazonaws.com/123456789012/other"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := SqsGenerator{}
			g.Filter = tt.filters
			if got := g.shouldAppendQueueAttributeResource(policyResource, policy); got != tt.appendPolicy {
				t.Fatalf("shouldAppendQueueAttributeResource(policy) = %t, want %t", got, tt.appendPolicy)
			}
			if got := g.shouldAppendQueueAttributeResource(redrivePolicyResource, redrivePolicy); got != tt.appendRedrivePolicy {
				t.Fatalf("shouldAppendQueueAttributeResource(redrive_policy) = %t, want %t", got, tt.appendRedrivePolicy)
			}
			if got := g.shouldAppendQueueAttributeResource(redriveAllowPolicyResource, redriveAllowPolicy); got != tt.appendAllowPolicy {
				t.Fatalf("shouldAppendQueueAttributeResource(redrive_allow_policy) = %t, want %t", got, tt.appendAllowPolicy)
			}
		})
	}
}

func TestSqsQueueMissing(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "typed missing", err: &sqstypes.QueueDoesNotExist{}, want: true},
		{name: "wrapped typed missing", err: errors.Join(errors.New("wrapper"), &sqstypes.QueueDoesNotExist{}), want: true},
		{name: "generic", err: errors.New("boom"), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sqsQueueMissing(tt.err); got != tt.want {
				t.Fatalf("sqsQueueMissing(%v) = %t, want %t", tt.err, got, tt.want)
			}
		})
	}
}

func assertSqsHeredoc(t *testing.T, value interface{}) {
	t.Helper()

	policy, ok := value.(string)
	if !ok {
		t.Fatalf("value has type %T, want string", value)
	}
	if !strings.HasPrefix(policy, "<<POLICY\n") || !strings.HasSuffix(policy, "\nPOLICY") {
		t.Fatalf("value %q is not wrapped as a POLICY heredoc", policy)
	}
}

func TestSqsPostConvertHookEscapesPolicyVariables(t *testing.T) {
	policy := newSqsQueueAttributeResource("https://sqs.us-east-1.amazonaws.com/123456789012/orders", "orders", "", sqsQueueAttributeResources[0])
	policy.Item = map[string]interface{}{"policy": `{"Condition":"${aws:PrincipalTag/team}"}`}
	g := SqsGenerator{}
	g.Resources = []terraformutils.Resource{policy}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if got, _ := policy.Item["policy"].(string); !strings.Contains(got, `"$${aws:PrincipalTag/team}"`) {
		t.Fatalf("policy variable was not escaped once: %q", got)
	}
}
