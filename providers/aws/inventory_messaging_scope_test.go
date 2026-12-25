//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestInventoryMessagingRejectsTargetCoverage(t *testing.T) {
	// A fabricated empty target list must not establish absence when there
	// is no metadata-only reader for the target array.
	s := inventory.Snapshot{
		Version: inventory.Version, Provider: "aws", Region: "us-east-1", Account: "123456789012",
		Collections: []inventory.Collection{{
			Type: "aws_cloudwatch_event_target", Status: inventory.Complete, Resources: []inventory.Resource{},
		}},
	}
	if err := s.Normalize(); err == nil {
		t.Fatal("accepted unsupported EventBridge target coverage")
	}
}

func TestInventoryMessagingForeignSubscriberReview(t *testing.T) {
	c := computeFixture(t, "aws_sns_topic_subscription", func(r *http.Request) (*http.Response, error) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		action := r.PostForm.Get("Action")
		if action == "ListTopics" {
			return snsQueryResponse(action, "<Topics><member><TopicArn>"+msgTopic+"</TopicArn></member></Topics>")
		}
		return snsQueryResponse(action, "<Subscriptions><member><SubscriptionArn>"+msgTopic+":"+msgUUID+"</SubscriptionArn><Owner>222222222222</Owner><TopicArn>"+msgTopic+"</TopicArn><Protocol>sqs</Protocol><Endpoint>"+msgQueue+"</Endpoint></member></Subscriptions>")
	})
	s := inventory.Snapshot{Version: inventory.Version, Provider: "aws", Region: "us-east-1", Account: "123456789012", Collections: []inventory.Collection{c}}
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "empty.tfstate")
	if err := os.WriteFile(path, []byte(`{"version":4,"resources":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := adoption.CompareSnapshot(s, []string{path}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
	if err != nil || len(report.Findings) != 1 {
		t.Fatalf("foreign subscriber invalidated review: %+v, %v", report, err)
	}
	if f := report.Findings[0]; f.Status != "controller_or_external" || f.Account != "222222222222" || len(f.Owners) != 0 || f.Block != "" {
		t.Fatalf("misclassified foreign subscriber: %+v", f)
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
