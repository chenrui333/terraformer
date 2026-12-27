// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// The facade embeds a second service. Skips must not end there.
func TestFacadeForwardsSkips(t *testing.T) {
	wrapped := &SnsGenerator{}
	skips := &importreport.Skips{}
	(&AwsFacade{service: wrapped}).CollectSkips(skips)
	wrapped.CountObjects(importreport.ReasonCredential, "aws_sns_topic", 2)
	if got := skips.All(); len(got) != 1 || got[0].Objects != 2 {
		t.Errorf("got %v", got)
	}
}

func TestOptionalSkipReasons(t *testing.T) {
	apiError := func(status int, code string) error {
		return &smithyhttp.ResponseError{Response: &smithyhttp.Response{Response: &http.Response{StatusCode: status}},
			Err: &smithy.GenericAPIError{Code: code, Message: "canary"}}
	}
	for _, tc := range []struct {
		err   error
		want  importreport.Reason
		fails bool
	}{
		{apiError(400, "UnsupportedOperation"), importreport.ReasonUnavailable, false},
		{apiError(400, "SomethingElse"), importreport.ReasonIncompleteDiscovery, false},
		{apiError(404, "NoSuchThing"), "", false},
		{apiError(403, "AccessDenied"), importreport.ReasonPermission, true},
		{errors.New("connection reset"), importreport.ReasonIncompleteDiscovery, true},
	} {
		skips := &importreport.Skips{}
		s := &AWSService{}
		s.CollectSkips(skips)
		// Loaders name types with and without the provider prefix.
		err := s.loadOptional("things", func() error { return tc.err }, "aws_sample_thing", "sample_other")
		if (err != nil) != tc.fails {
			t.Fatalf("%v: got %v", tc.err, err)
		}
		if tc.fails {
			if got := importreport.ReasonFor(err, importreport.ReasonIncompleteDiscovery); got != tc.want {
				t.Errorf("%v: reason %s, want %s", tc.err, got, tc.want)
			}
			continue
		}
		var want []importreport.Skip
		if tc.want != "" {
			want = []importreport.Skip{{Reason: tc.want, Type: "aws_sample_other", Lists: 1}, {Reason: tc.want, Type: "aws_sample_thing", Lists: 1}}
		}
		if got := skips.All(); !slices.Equal(got, want) {
			t.Errorf("%v: got %v, want %v", tc.err, got, want)
		}
	}
}

// Only a writer in another region proves that the region imports the cluster.
func TestGlobalClusterReasons(t *testing.T) {
	member := func(region string) []rdstypes.GlobalClusterMember {
		return []rdstypes.GlobalClusterMember{{IsWriter: aws.Bool(true), DBClusterArn: aws.String("arn:aws:rds:" + region + ":123456789012:cluster:orders")}}
	}
	for _, tc := range []struct {
		status, engine string
		members        []rdstypes.GlobalClusterMember
		want           importreport.Reason
	}{
		{"available", "aurora-mysql", member("us-west-2"), importreport.ReasonOwnership},
		{"available", "aurora-mysql", nil, importreport.ReasonUnsupported},
		{"available", "docdb", member("us-west-2"), importreport.ReasonUnsupported},
		{"modifying", "aurora-mysql", member("us-west-2"), importreport.ReasonNotReady},
	} {
		cluster := rdstypes.GlobalCluster{Status: &tc.status, Engine: &tc.engine, GlobalClusterMembers: tc.members}
		if rdsLocalGlobalCluster(cluster, "us-east-1") {
			t.Errorf("%+v is local", tc)
		}
		if got := rdsGlobalClusterSkip(cluster, "us-east-1"); got != tc.want {
			t.Errorf("%+v: got %s", tc, got)
		}
	}
	for members, want := range map[string]importreport.Reason{
		"": importreport.ReasonNotReady,
		`<GlobalReplicationGroupMember><Role>PRIMARY</Role><ReplicationGroupRegion>us-west-2</ReplicationGroupRegion></GlobalReplicationGroupMember>`: importreport.ReasonOwnership,
		`<GlobalReplicationGroupMember><Role>PRIMARY</Role><ReplicationGroupRegion>us-east-1</ReplicationGroupRegion></GlobalReplicationGroupMember>`: importreport.ReasonNotReady,
	} {
		g, svc := elastiCacheTestDiscovery(t, func(string) (int, string) {
			return 200, `<GlobalReplicationGroups><GlobalReplicationGroup><Status>available</Status><GlobalReplicationGroupId>abcde-orders</GlobalReplicationGroupId>
				<Members>` + members + `</Members></GlobalReplicationGroup></GlobalReplicationGroups>`
		})
		skips := &importreport.Skips{}
		g.CollectSkips(skips)
		if err := g.loadGlobalReplicationGroups(svc, "us-east-1"); err != nil {
			t.Fatal(err)
		}
		if got := skips.All(); len(got) != 1 || got[0].Reason != want {
			t.Errorf("%q: got %v, want %s", members, got, want)
		}
	}
}

func TestSNSSubscriptionReasons(t *testing.T) {
	const topic = "arn:aws:sns:us-east-1:111111111111:orders"
	const subscription = topic + ":1"
	for _, tc := range []struct {
		arn, owner, protocol, endpoint string
		want                           importreport.Reason
	}{
		{subscription, "111111111111", "sqs", "arn:aws:sqs:us-east-1:111111111111:orders", ""},
		{"PendingConfirmation", "111111111111", "https", "https://example.com", importreport.ReasonNotReady},
		{"Deleted", "111111111111", "https", "https://example.com", importreport.ReasonDeleted},
		{subscription, "222222222222", "sqs", "x", importreport.ReasonOwnership},
		{subscription, "111111111111", "email", "x@example.com", importreport.ReasonUnsupported},
		{subscription, "111111111111", "https", "https://user:pw@example.com", importreport.ReasonCredential},
	} {
		if _, got := newSNSSubscriptionResource(topic, snstypes.Subscription{
			SubscriptionArn: &tc.arn, Owner: &tc.owner, Protocol: &tc.protocol, Endpoint: &tc.endpoint,
		}); got != tc.want {
			t.Errorf("%s %s: got %q, want %q", tc.arn, tc.protocol, got, tc.want)
		}
	}
}
