//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestInventoryMessagingTargetScope(t *testing.T) {
	for _, tc := range []struct {
		name, arn string
		want      int
		link      inventory.Link
	}{
		{"remote-bus", "arn:aws:events:us-west-2:222222222222:event-bus/orders", 1, inventory.Link{Type: "aws_cloudwatch_event_bus", ID: "orders", Relation: "destination", Account: "222222222222", Region: "us-west-2"}},
		{"api-destination", msgEvents + "api-destination/private-response/123", 1, inventory.Link{}},
		{"qualified-function", "arn:aws:lambda:us-east-1:123456789012:function:orders:private-response", 1, inventory.Link{}},
		{"queue-query", msgQueue + "?private-response", 0, inventory.Link{}},
		{"foreign-partition", "arn:aws-cn:sqs:cn-north-1:123456789012:orders", 0, inventory.Link{}},
		{"topic-userinfo", msgTopic + "@private-response", 0, inventory.Link{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := computeFixture(t, "aws_cloudwatch_event_target", func(r *http.Request) (*http.Response, error) {
				if !strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".SelectResourceConfig") {
					t.Fatal("unsafe target read")
				}
				row := `{"arn":"` + msgEvents + `rule/daily","configuration":{"Name":"daily","Targets":[{"Id":"send","Arn":"` + tc.arn + `","DeadLetterConfig":{"Arn":"` + msgQueue + `-dead"},"HttpParameters":{"HeaderParameters":{"token":"private-response"}}}]}}`
				b, err := json.Marshal([]string{row})
				if err != nil {
					t.Fatal(err)
				}
				return discoveryXML(200, `{"Results":`+string(b)+`}`)
			})
			if c.Status != inventory.Incomplete || len(c.Resources) != tc.want {
				t.Fatal(c)
			}
			if tc.want == 0 {
				return
			}
			r := c.Resources[0]
			if r.ID != "daily/send" || !slices.Contains(r.Links, inventory.Link{Type: "aws_cloudwatch_event_rule", ID: "daily", Relation: "rule"}) || !slices.Contains(r.Links, inventory.Link{Type: "aws_sqs_queue", ID: msgQueue + "-dead", Relation: "dead-letter-queue", Region: "us-east-1", Account: "123456789012"}) {
				t.Fatal(r)
			}
			if tc.link.ID == "" && len(r.Links) != 2 || tc.link.ID != "" && !slices.Contains(r.Links, tc.link) {
				t.Fatal(r.Links)
			}
		})
	}
}

func TestInventoryMessagingSNSChildFailure(t *testing.T) {
	for _, mode := range []string{"denial", "bad-parent", "bad-endpoint", "repeated-subscription"} {
		t.Run(mode, func(t *testing.T) {
			c := computeFixture(t, "aws_sns_topic_subscription", func(r *http.Request) (*http.Response, error) {
				if err := r.ParseForm(); err != nil {
					t.Fatal(err)
				}
				action := r.PostForm.Get("Action")
				if action == "ListTopics" {
					return snsQueryResponse(action, "<Topics><member><TopicArn>"+msgTopic+"</TopicArn></member></Topics>")
				}
				if mode == "denial" {
					return discoveryXML(403, "<ErrorResponse><Error><Code>AccessDenied</Code></Error></ErrorResponse>")
				}
				parent, destination := msgTopic, msgQueue
				if mode == "bad-parent" {
					parent += "-other"
				}
				if mode == "bad-endpoint" {
					destination = "https://private-response@example.test/"
				}
				member := "<member><SubscriptionArn>" + msgTopic + ":" + msgUUID + "</SubscriptionArn><Owner>222222222222</Owner><TopicArn>" + parent + "</TopicArn><Protocol>sqs</Protocol><Endpoint>" + destination + "</Endpoint></member>"
				if mode == "repeated-subscription" {
					member += member
				}
				return snsQueryResponse(action, "<Subscriptions>"+member+"</Subscriptions>")
			})
			if c.Status != inventory.Incomplete || c.Permission != "" {
				t.Fatal(c)
			}
			if mode == "repeated-subscription" {
				if len(c.Resources) != 1 || c.Resources[0].OwnerAccount != "222222222222" || c.Resources[0].Ownership != "external" {
					t.Fatal(c)
				}
			} else if len(c.Resources) != 0 {
				t.Fatal(c)
			}
		})
	}
}
