// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestSNSImportIDs(t *testing.T) {
	arn := "arn:aws:sns:us-east-1:123456789012:topic-a"
	tests := []struct {
		name string
		got  string
		want string
	}{
		{name: "topic policy", got: snsTopicPolicyImportID(arn), want: arn},
		{name: "topic data protection policy", got: snsTopicDataProtectionPolicyImportID(arn), want: arn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Fatalf("import ID = %q, want %q", tt.got, tt.want)
			}
		})
	}
}

func TestNewSNSTopicPolicyResource(t *testing.T) {
	arn := "arn:aws:sns:us-east-1:123456789012:topic-a"
	resource, ok := newSNSTopicPolicyResource(arn, "topic-a", &sns.GetTopicAttributesOutput{
		Attributes: map[string]string{
			snsTopicAttributeOwner:    "123456789012",
			snsTopicAttributePolicy:   `{"Statement":[]}`,
			snsTopicAttributeTopicARN: arn,
		},
	})
	assertMessagingResource(t, resource, ok, snsTopicPolicyResourceType, arn, map[string]string{
		"arn":    arn,
		"owner":  "123456789012",
		"policy": `{"Statement":[]}`,
	})

	if _, ok := newSNSTopicPolicyResource("", "topic-a", &sns.GetTopicAttributesOutput{}); ok {
		t.Fatal("empty topic ARN should be skipped")
	}
	if _, ok := newSNSTopicPolicyResource(arn, "topic-a", &sns.GetTopicAttributesOutput{}); ok {
		t.Fatal("missing policy should be skipped")
	}
}

func TestNewSNSTopicDataProtectionPolicyResource(t *testing.T) {
	arn := "arn:aws:sns:us-east-1:123456789012:topic-a"
	resource, ok := newSNSTopicDataProtectionPolicyResource(arn, "topic-a", &sns.GetDataProtectionPolicyOutput{
		DataProtectionPolicy: aws.String(`{"Name":"protect"}`),
	})
	assertMessagingResource(t, resource, ok, snsTopicDataProtectionPolicyType, arn, map[string]string{
		"arn":    arn,
		"policy": `{"Name":"protect"}`,
	})

	if _, ok := newSNSTopicDataProtectionPolicyResource("", "topic-a", &sns.GetDataProtectionPolicyOutput{DataProtectionPolicy: aws.String(`{}`)}); ok {
		t.Fatal("empty topic ARN should be skipped")
	}
	if _, ok := newSNSTopicDataProtectionPolicyResource(arn, "topic-a", &sns.GetDataProtectionPolicyOutput{}); ok {
		t.Fatal("empty data protection policy should be skipped")
	}
}

func TestSNSDataProtectionPolicyOptionalErrors(t *testing.T) {
	notFoundTests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "typed not found", err: &snstypes.NotFoundException{}, want: true},
		{name: "typed resource not found", err: &snstypes.ResourceNotFoundException{}, want: true},
		{name: "generic resource not found", err: &smithy.GenericAPIError{Code: "ResourceNotFoundException"}, want: true},
		{name: "authorization is not not-found", err: &snstypes.AuthorizationErrorException{}, want: false},
	}
	for _, tt := range notFoundTests {
		t.Run(tt.name, func(t *testing.T) {
			if got := snsDataProtectionPolicyNotFound(tt.err); got != tt.want {
				t.Fatalf("not found = %t, want %t", got, tt.want)
			}
		})
	}

	unavailableTests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "denied reads fail discovery", err: &snstypes.AuthorizationErrorException{}, want: false},
		{name: "generic access denied", err: &smithy.GenericAPIError{Code: "AccessDeniedException"}, want: false},
		{name: "unsupported operation", err: &smithy.GenericAPIError{Code: "UnsupportedOperationException"}, want: true},
		{name: "not found is handled separately", err: &snstypes.NotFoundException{}, want: false},
		{name: "unexpected", err: &smithy.GenericAPIError{Code: "InternalError"}, want: false},
	}
	for _, tt := range unavailableTests {
		t.Run(tt.name, func(t *testing.T) {
			if got := snsDataProtectionPolicyUnsupported(tt.err); got != tt.want {
				t.Fatalf("read unavailable = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestSNSTopicSupportsDataProtectionPolicy(t *testing.T) {
	tests := []struct {
		name      string
		topicName string
		want      bool
	}{
		{name: "standard", topicName: "topic-a", want: true},
		{name: "fifo", topicName: "topic-a.fifo", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := snsTopicSupportsDataProtectionPolicy(tt.topicName); got != tt.want {
				t.Fatalf("supports data protection policy = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestSNSPostConvertHookRemovesInlinePolicyWhenSplitPolicyExists(t *testing.T) {
	arn := "arn:aws:sns:us-east-1:123456789012:topic-a"
	topic := terraformutils.NewSimpleResource(arn, "topic-a", snsTopicResourceType, "aws", snsAllowEmptyValues)
	topic.Item = map[string]interface{}{
		"name":              "topic-a",
		"policy":            `{"Condition":"${aws:username}"}`,
		"signature_version": "0",
	}
	policy := terraformutils.NewSimpleResource(arn, "topic-policy-a", snsTopicPolicyResourceType, "aws", snsAllowEmptyValues)
	policy.Item = map[string]interface{}{
		"arn":    arn,
		"policy": `{"Condition":"${aws:username}"}`,
	}
	g := SnsGenerator{}
	g.Resources = []terraformutils.Resource{topic, policy}

	if err := g.PostConvertHook(); err != nil {
		t.Fatalf("PostConvertHook() error = %v", err)
	}
	if _, ok := g.Resources[0].Item["policy"]; ok {
		t.Fatal("topic inline policy was not removed when split topic policy exists")
	}
	if _, ok := g.Resources[0].Item["signature_version"]; ok {
		t.Fatal("unset signature version was kept as zero, which the provider rejects")
	}
	policyValue, ok := g.Resources[1].Item["policy"].(string)
	if !ok {
		t.Fatalf("split policy type = %T, want string", g.Resources[1].Item["policy"])
	}
	if !strings.HasPrefix(policyValue, "<<POLICY\n") || !strings.HasSuffix(policyValue, "\nPOLICY") {
		t.Fatalf("policy was not heredoc wrapped: %q", policyValue)
	}
	if !strings.Contains(policyValue, "$${aws:username}") {
		t.Fatalf("policy interpolation was not escaped: %q", policyValue)
	}
}

func snsQueryResponse(action, result string) (*http.Response, error) {
	return discoveryXML(200, "<"+action+"Response><"+action+"Result>"+result+"</"+action+"Result></"+action+"Response>")
}

func TestSNSDiscoverySubscriptionOwnership(t *testing.T) {
	const (
		topic = "arn:aws:sns:us-east-1:123456789012:alerts"
		gone  = "arn:aws:sns:us-east-1:123456789012:gone"
	)
	member := func(id, owner, protocol, endpoint string) string {
		return "<member><SubscriptionArn>" + id + "</SubscriptionArn><Owner>" + owner + "</Owner><Protocol>" + protocol +
			"</Protocol><Endpoint>" + endpoint + "</Endpoint></member>"
	}
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		switch action := r.PostForm.Get("Action"); action {
		case "ListTopics":
			return snsQueryResponse(action, "<Topics><member><TopicArn>"+gone+"</TopicArn></member><member><TopicArn>"+topic+"</TopicArn></member></Topics>")
		case "GetTopicAttributes":
			if r.PostForm.Get("TopicArn") == gone {
				return discoveryXML(404, "<ErrorResponse><Error><Type>Sender</Type><Code>NotFound</Code><Message>Topic does not exist</Message></Error></ErrorResponse>")
			}
			return snsQueryResponse(action, "<Attributes/>")
		case "GetDataProtectionPolicy":
			return snsQueryResponse(action, "<DataProtectionPolicy/>")
		case "ListSubscriptionsByTopic":
			if r.PostForm.Get("NextToken") == "" {
				return snsQueryResponse(action, "<Subscriptions>"+
					member("PendingConfirmation", "123456789012", "https", "https://example.test/sns")+
					member("Deleted", "123456789012", "sqs", "arn:aws:sqs:us-east-1:123456789012:old")+
					member(topic+":foreign", "210987654321", "sqs", "arn:aws:sqs:us-east-1:210987654321:partner")+
					"</Subscriptions><NextToken>second</NextToken>")
			}
			return snsQueryResponse(action, "<Subscriptions>"+
				member(topic+":secret", "123456789012", "https", "https://example.test/sns?token=value")+
				member(topic+":own", "123456789012", "https", "https://example.test/sns")+"</Subscriptions>")
		default:
			t.Fatalf("unexpected action %s", action)
			return nil, nil
		}
	})
	g := &SnsGenerator{AWSService: service}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != topic || g.Resources[1].InstanceState.ID != topic+":own" {
		t.Fatalf("unexpected inventory: %#v", g.Resources)
	}
	// Provider read never sets these; without them the first plan is an update.
	attributes := g.Resources[1].InstanceState.Attributes
	if attributes["confirmation_timeout_in_minutes"] != "1" || attributes["endpoint_auto_confirms"] != "false" {
		t.Fatalf("missing provider defaults: %v", attributes)
	}
}

func TestSNSDefaultTopicPolicy(t *testing.T) {
	const topic = "arn:aws:sns:us-east-1:123456789012:alerts"
	standard := `{"Version":"2008-10-17","Id":"__default_policy_ID","Statement":[{"Sid":"__default_statement_ID","Effect":"Allow",` +
		`"Principal":{"AWS":"*"},"Action":["SNS:GetTopicAttributes","SNS:SetTopicAttributes","SNS:AddPermission",` +
		`"SNS:RemovePermission","SNS:DeleteTopic","SNS:Subscribe","SNS:ListSubscriptionsByTopic","SNS:Publish"],` +
		`"Resource":"` + topic + `","Condition":{"StringEquals":{"AWS:SourceOwner":"123456789012"}}}]}`
	for name, tc := range map[string]struct {
		policy string
		want   bool
	}{
		"default":          {standard, true},
		"with receive":     {strings.Replace(standard, `"SNS:Publish"`, `"SNS:Publish","SNS:Receive"`, 1), true},
		"narrowed actions": {strings.Replace(standard, `"SNS:DeleteTopic",`, "", 1), false},
		"other account":    {strings.Replace(standard, `"AWS:SourceOwner":"123456789012"`, `"AWS:SourceOwner":"210987654321"`, 1), false},
		"public":           {strings.Replace(standard, `,"Condition":{"StringEquals":{"AWS:SourceOwner":"123456789012"}}`, "", 1), false},
		"service grant":    {strings.Replace(standard, `{"AWS":"*"}`, `{"Service":"s3.amazonaws.com"}`, 1), false},
		"invalid":          {"{", false},
	} {
		if got := snsDefaultTopicPolicy(topic, tc.policy); got != tc.want {
			t.Errorf("%s: default = %t, want %t", name, got, tc.want)
		}
	}
}

func TestSNSTopicFilterKeepsSelectedChildrenOfOtherTopics(t *testing.T) {
	const prefix = "arn:aws:sns:us-east-1:123456789012:"
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		topic := r.PostForm.Get("TopicArn") + r.PostForm.Get("ResourceArn")
		if topic == prefix+"unrelated" {
			t.Fatal("read a topic no filter names")
		}
		switch action := r.PostForm.Get("Action"); action {
		case "ListTopics":
			var topics string
			for _, name := range []string{"first", "second", "unrelated"} {
				topics += "<member><TopicArn>" + prefix + name + "</TopicArn></member>"
			}
			return snsQueryResponse(action, "<Topics>"+topics+"</Topics>")
		case "GetTopicAttributes":
			return snsQueryResponse(action, "<Attributes><entry><key>Policy</key><value>{}</value></entry></Attributes>")
		case "GetDataProtectionPolicy":
			return snsQueryResponse(action, "<DataProtectionPolicy/>")
		default:
			var members string
			for _, id := range []string{"a", "b"} {
				members += "<member><SubscriptionArn>" + topic + ":" + id + "</SubscriptionArn><Protocol>sqs</Protocol></member>"
			}
			return snsQueryResponse(action, "<Subscriptions>"+members+"</Subscriptions>")
		}
	})
	g := &SnsGenerator{AWSService: service}
	g.Filter = []terraformutils.ResourceFilter{
		{ServiceName: "sns_topic", FieldPath: "id", AcceptableValues: []string{prefix + "first"}},
		{ServiceName: "sns_topic_subscription", FieldPath: "id", AcceptableValues: []string{prefix + "second:b"}},
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	g.InitialCleanup()
	assertResourceIDs(t, g.Resources, "aws_sns_topic "+prefix+"first", "aws_sns_topic_policy "+prefix+"first",
		"aws_sns_topic_subscription "+prefix+"second:b")
}
