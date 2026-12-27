// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/smithy-go"
)

func TestNewDocDBEventSubscriptionResource(t *testing.T) {
	resource, ok := newDocDBEventSubscriptionResource(rdstypes.EventSubscription{
		CustSubscriptionId: aws.String("events-prod"),
		Status:             aws.String("active"),
	})
	if !ok {
		t.Fatal("newDocDBEventSubscriptionResource() ok = false, want true")
	}
	if got, want := resource.InstanceInfo.Type, "aws_docdb_event_subscription"; got != want {
		t.Fatalf("resource type = %q, want %q", got, want)
	}
	if got, want := resource.InstanceState.ID, "events-prod"; got != want {
		t.Fatalf("resource ID = %q, want %q", got, want)
	}
	if got, want := resource.ResourceName, "tfer--event_subscription_events-prod"; got != want {
		t.Fatalf("resource name = %q, want %q", got, want)
	}
	if !computeDBTestStringSliceContains(resource.IgnoreKeys, "^name_prefix$") {
		t.Fatalf("event subscription IgnoreKeys = %v, want ^name_prefix$", resource.IgnoreKeys)
	}

	if _, ok := newDocDBEventSubscriptionResource(rdstypes.EventSubscription{
		CustSubscriptionId: aws.String("events-prod"),
		Status:             aws.String("creating"),
	}); ok {
		t.Fatal("creating event subscription should be skipped")
	}
	if _, ok := newDocDBEventSubscriptionResource(rdstypes.EventSubscription{
		Status: aws.String("active"),
	}); ok {
		t.Fatal("event subscription with empty name should be skipped")
	}
}

func TestDocDBStatusPredicates(t *testing.T) {
	if !docDBEventSubscriptionStatusImportable("ACTIVE") {
		t.Fatal("ACTIVE event subscription should be importable")
	}
	if docDBEventSubscriptionStatusImportable("modifying") {
		t.Fatal("modifying event subscription should be skipped")
	}
}

func TestDocDBLoadOptionalResourcesContinuesAfterError(t *testing.T) {
	g := &DocDBGenerator{}
	client := &fakeDocDBDescribeEventSubscriptionsClient{
		t:   t,
		err: &smithy.GenericAPIError{Code: "UnsupportedOperationException"},
	}
	called := false

	err := g.loadOptionalResources([]docDBOptionalResourceLoader{
		{name: "event subscriptions", load: func() error { return g.getEventSubscriptions(client, docDBTestOwner()) }},
		{name: "next", load: func() error {
			called = true
			return nil
		}},
	})

	if err != nil {
		t.Fatalf("loadOptionalResources() error = %v, want nil", err)
	}
	if !called {
		t.Fatal("loadOptionalResources() should continue after skippable optional loader error")
	}
}

func TestDocDBLoadOptionalResourcesPropagatesUnexpectedError(t *testing.T) {
	boom := errors.New("boom")
	g := &DocDBGenerator{}
	called := false

	err := g.loadOptionalResources([]docDBOptionalResourceLoader{
		{name: "event subscriptions", load: func() error { return boom }},
		{name: "next", load: func() error {
			called = true
			return nil
		}},
	})

	if !errors.Is(err, boom) {
		t.Fatalf("loadOptionalResources() error = %v, want wrapped boom", err)
	}
	if called {
		t.Fatal("loadOptionalResources() should stop after unexpected loader error")
	}
}

func docDBTestOwner() *engineOwner {
	return newEngineOwner(rdstypes.DBCluster{DBClusterIdentifier: aws.String("documents"), Engine: aws.String(docDBEngine)})
}

func TestDocDBLoadEventSubscriptionsPaginates(t *testing.T) {
	g := &DocDBGenerator{}
	client := &fakeDocDBDescribeEventSubscriptionsClient{
		t: t,
		pages: []*rds.DescribeEventSubscriptionsOutput{
			{
				EventSubscriptionsList: []rdstypes.EventSubscription{
					{CustSubscriptionId: aws.String("events-a"), SourceType: aws.String("db-cluster"), SourceIdsList: []string{"documents"}, Status: aws.String("active")},
				},
				Marker: aws.String("page-2"),
			},
			{
				EventSubscriptionsList: []rdstypes.EventSubscription{
					{CustSubscriptionId: aws.String("events-b"), SourceType: aws.String("db-cluster"), SourceIdsList: []string{"documents"}, Status: aws.String("active")},
					{CustSubscriptionId: aws.String("events-c"), SourceType: aws.String("db-cluster"), SourceIdsList: []string{"documents"}, Status: aws.String("creating")},
				},
			},
		},
	}

	if err := g.getEventSubscriptions(client, docDBTestOwner()); err != nil {
		t.Fatalf("getEventSubscriptions() error = %v", err)
	}
	if got, want := client.calls, 2; got != want {
		t.Fatalf("DescribeEventSubscriptions calls = %d, want %d", got, want)
	}
	if got, want := client.markers, []string{"", "page-2"}; !stringSlicesEqual(got, want) {
		t.Fatalf("DescribeEventSubscriptions markers = %#v, want %#v", got, want)
	}
	if got, want := len(g.Resources), 2; got != want {
		t.Fatalf("len(Resources) = %d, want %d", got, want)
	}
}

func TestDocDBLoadEventSubscriptionsPropagatesError(t *testing.T) {
	boom := errors.New("boom")
	g := &DocDBGenerator{}
	client := &fakeDocDBDescribeEventSubscriptionsClient{
		t:   t,
		err: boom,
	}

	if err := g.getEventSubscriptions(client, docDBTestOwner()); !errors.Is(err, boom) {
		t.Fatalf("getEventSubscriptions() error = %v, want boom", err)
	}
	if len(g.Resources) != 0 {
		t.Fatalf("len(Resources) = %d, want 0", len(g.Resources))
	}
}

type fakeDocDBDescribeEventSubscriptionsClient struct {
	t       *testing.T
	pages   []*rds.DescribeEventSubscriptionsOutput
	err     error
	calls   int
	markers []string
}

func (c *fakeDocDBDescribeEventSubscriptionsClient) DescribeEventSubscriptions(_ context.Context, input *rds.DescribeEventSubscriptionsInput, _ ...func(*rds.Options)) (*rds.DescribeEventSubscriptionsOutput, error) {
	c.t.Helper()
	if input.Marker == nil {
		c.markers = append(c.markers, "")
	} else {
		c.markers = append(c.markers, *input.Marker)
	}
	if c.err != nil {
		return nil, c.err
	}
	if c.calls >= len(c.pages) {
		c.t.Fatalf("unexpected DescribeEventSubscriptions call %d", c.calls+1)
	}
	page := c.pages[c.calls]
	c.calls++
	return page, nil
}
