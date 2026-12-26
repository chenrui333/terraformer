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

const (
	msgQueue  = "arn:aws:sqs:us-east-1:123456789012:orders"
	msgURL    = "https://sqs.us-east-1.amazonaws.com/123456789012/orders"
	msgTopic  = "arn:aws:sns:us-east-1:123456789012:orders"
	msgEvents = "arn:aws:events:us-east-1:123456789012:"
	msgKafka  = "arn:aws:kafka:us-east-1:123456789012:"
	msgUUID   = "12345678-1234-1234-1234-123456789012"
)

func TestInventoryMessagingQueue(t *testing.T) {
	for _, mode := range []string{"valid", "unsafe-url", "wrong-arn", "denied", "foreign-dlq", "duplicate-key", "repeated-page"} {
		t.Run(mode, func(t *testing.T) {
			c := computeFixture(t, "aws_sqs_queue", func(r *http.Request) (*http.Response, error) {
				var req struct {
					MaxResults          int
					NextToken, QueueURL string
					AttributeNames      []string
				}
				if json.NewDecoder(r.Body).Decode(&req) != nil {
					t.Fatal("invalid request")
				}
				switch r.Header.Get("X-Amz-Target") {
				case "AmazonSQS.ListQueues":
					if req.MaxResults == 0 {
						t.Fatal("SQS suppresses pagination without MaxResults")
					}
					if req.NextToken == "" || mode == "repeated-page" {
						return sqsDiscoveryResponse(200, `{"QueueUrls":[],"NextToken":"more"}`)
					}
					url := msgURL
					if mode == "unsafe-url" {
						url += "?private-response"
					}
					return sqsDiscoveryResponse(200, `{"QueueUrls":["`+url+`"]}`)
				case "AmazonSQS.GetQueueAttributes":
					broad := slices.ContainsFunc(req.AttributeNames, func(name string) bool {
						return name == "All" || name == "Policy" || name == "RedriveAllowPolicy" || name == "ContentBasedDeduplication"
					})
					if req.QueueURL != msgURL || broad || !slices.Contains(req.AttributeNames, "QueueArn") || !slices.Contains(req.AttributeNames, "RedrivePolicy") {
						t.Fatal("unsafe or overly broad queue read")
					}
					if mode == "denied" {
						return sqsDiscoveryResponse(400, `{"__type":"AccessDenied"}`)
					}
					arn, dlq := msgQueue, msgQueue+"-dead"
					if mode == "wrong-arn" {
						arn += "-other"
					}
					if mode == "foreign-dlq" {
						dlq = strings.Replace(dlq, "us-east-1", "us-west-2", 1)
					}
					policy := `{"deadLetterTargetArn":"` + dlq + `","maxReceiveCount":"5"}`
					if mode == "duplicate-key" {
						policy = `{"deadLetterTargetArn":"private-response",` + policy[1:]
					}
					b, err := json.Marshal(map[string]any{"Attributes": map[string]string{"QueueArn": arn, "RedrivePolicy": policy, "Policy": "private-response"}})
					if err != nil {
						t.Fatal(err)
					}
					return sqsDiscoveryResponse(200, string(b))
				}
				t.Fatal("unexpected queue read")
				return nil, nil
			})
			if mode != "valid" {
				if c.Status != inventory.Incomplete || c.Permission != "" || len(c.Resources) != 0 {
					t.Fatal(c)
				}
				return
			}
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != msgQueue || c.Resources[0].Config["max_receive_count"] != "5" || !slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "dead-letter-queue", Type: c.Type, ID: msgQueue + "-dead"}) {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryMessagingSNS(t *testing.T) {
	const destination = "arn:aws:sqs:us-west-2:222222222222:orders"
	for _, kind := range []string{"aws_sns_topic", "aws_sns_topic_subscription"} {
		c := computeFixture(t, kind, func(r *http.Request) (*http.Response, error) {
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			action := r.PostForm.Get("Action")
			if action == "ListTopics" {
				return snsQueryResponse(action, "<Topics><member><TopicArn>"+msgTopic+"</TopicArn></member></Topics>")
			}
			if kind != "aws_sns_topic_subscription" || action != "ListSubscriptionsByTopic" || r.PostForm.Get("TopicArn") != msgTopic {
				t.Fatal("unscoped subscription read")
			}
			member := func(id, protocol, endpoint string) string {
				return "<member><SubscriptionArn>" + id + "</SubscriptionArn><Owner>123456789012</Owner><TopicArn>" + msgTopic + "</TopicArn><Protocol>" + protocol + "</Protocol><Endpoint>" + endpoint + "</Endpoint></member>"
			}
			if r.PostForm.Get("NextToken") == "" {
				return snsQueryResponse(action, "<Subscriptions>"+member("PendingConfirmation", "email", "private-response")+member(msgTopic+":"+msgUUID, "https", "https://example.test/?private-response")+"</Subscriptions><NextToken>more</NextToken>")
			}
			return snsQueryResponse(action, "<Subscriptions>"+member(msgTopic+":2"+msgUUID[1:], "sqs", destination)+"</Subscriptions>")
		})
		if c.Status != inventory.Complete {
			t.Fatal(c)
		}
		if kind == "aws_sns_topic" {
			if len(c.Resources) != 1 || c.Resources[0].ID != msgTopic {
				t.Fatal(c)
			}
		} else if len(c.Resources) != 2 || len(c.Resources[0].Links) != 1 || c.Resources[0].Links[0].ID != msgTopic || !slices.Contains(c.Resources[1].Links, inventory.Link{Relation: "queue", Type: "aws_sqs_queue", ID: destination, Account: "222222222222", Region: "us-west-2"}) {
			t.Fatal(c)
		}
	}
}

func TestInventoryMessagingEvents(t *testing.T) {
	for _, kind := range []string{"aws_cloudwatch_event_bus", "aws_cloudwatch_event_rule"} {
		c := computeFixture(t, kind, func(r *http.Request) (*http.Response, error) {
			var req struct{ NextToken, EventBusName string }
			if json.NewDecoder(r.Body).Decode(&req) != nil {
				t.Fatal("invalid request")
			}
			switch arnLastSegment(r.Header.Get("X-Amz-Target"), ".") {
			case "ListEventBuses":
				if req.NextToken == "" {
					return discoveryXML(200, `{"EventBuses":[{"Name":"default","Arn":"`+msgEvents+`event-bus/default"}],"NextToken":"more"}`)
				}
				return discoveryXML(200, `{"EventBuses":[{"Name":"sales","Arn":"`+msgEvents+`event-bus/sales","Policy":"private-response"}]}`)
			case "ListRules":
				if kind != "aws_cloudwatch_event_rule" || req.EventBusName == "" {
					t.Fatal("unscoped rule read")
				}
				if req.NextToken == "" {
					return discoveryXML(200, `{"Rules":[],"NextToken":"next"}`)
				}
				prefix := ""
				if req.EventBusName != "default" {
					prefix = req.EventBusName + "/"
				}
				return discoveryXML(200, `{"Rules":[{"Name":"daily","EventBusName":"`+req.EventBusName+`","Arn":"`+msgEvents+`rule/`+prefix+`daily","State":"ENABLED","EventPattern":"private-response"}]}`)
			}
			t.Fatal("unexpected events read")
			return nil, nil
		})
		if c.Status != inventory.Complete || len(c.Resources) != 2 {
			t.Fatal(c)
		}
		if kind == "aws_cloudwatch_event_bus" {
			if c.Resources[0].Ownership != "external" || c.Resources[1].ID != "sales" {
				t.Fatal(c)
			}
		} else if c.Resources[0].ID != "daily" || c.Resources[1].ID != "sales/daily" || c.Resources[1].Links[0].ID != "sales" {
			t.Fatal(c)
		}
	}
}

func TestInventoryMessagingProjections(t *testing.T) {
	const cluster = msgKafka + "cluster/orders/" + msgUUID + "-1"
	const config = msgKafka + "configuration/orders/" + msgUUID + "-1"
	for _, tc := range []struct {
		kind, source, row, dependency string
		fields                        []string
	}{
		{
			"aws_msk_cluster", "AWS::MSK::Cluster",
			`{"arn":"` + cluster + `","configuration":{"ClusterName":"orders","NumberOfBrokerNodes":3,"BrokerNodeGroupInfo":{"ClientSubnets":["subnet-12345678"]}},"relationships":[{"resourceType":"AWS::MSK::Configuration","resourceId":"` + config + `","resourceName":"private-response"}]}`,
			config, []string{"arn", "configuration.ClusterName", "configuration.NumberOfBrokerNodes", "configuration.BrokerNodeGroupInfo.ClientSubnets", "configuration.BrokerNodeGroupInfo.SecurityGroups", "relationships"},
		},
		{
			"aws_msk_serverless_cluster", "AWS::MSK::ServerlessCluster",
			`{"arn":"` + cluster + `","configuration":{"ClusterName":"orders","VpcConfigs":[{"SubnetIds":["subnet-12345678"],"SecurityGroups":["sg-12345678"]}]}}`,
			"sg-12345678", []string{"arn", "configuration.ClusterName", "configuration.VpcConfigs"},
		},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := computeFixture(t, tc.kind, func(r *http.Request) (*http.Response, error) {
				var req struct{ Expression, NextToken string }
				if json.NewDecoder(r.Body).Decode(&req) != nil || !strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".SelectResourceConfig") {
					t.Fatal("unsafe cluster read")
				}
				// Config cannot project members of an array of objects. Reject
				// unsupported selectors instead of returning an impossible row.
				fields, where, ok := strings.Cut(req.Expression, " WHERE ")
				if !ok || where != "resourceType = '"+tc.source+"'" {
					t.Fatal(req.Expression)
				}
				for field := range strings.SplitSeq(strings.TrimPrefix(fields, "SELECT "), ",") {
					if !slices.Contains(tc.fields, strings.TrimSpace(field)) {
						t.Fatalf("unsupported or unsafe Config projection %q", field)
					}
				}
				if req.NextToken == "" {
					return discoveryXML(200, `{"Results":[],"NextToken":"more"}`)
				}
				b, err := json.Marshal([]string{tc.row})
				if err != nil {
					t.Fatal(err)
				}
				return discoveryXML(200, `{"Results":`+string(b)+`}`)
			})
			if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].Ownership != "unknown" || c.Resources[0].ID != cluster || !slices.ContainsFunc(c.Resources[0].Links, func(l inventory.Link) bool { return l.ID == tc.dependency }) {
				t.Fatal(c)
			}
			if tc.kind == "aws_msk_cluster" && c.Resources[0].Config["number_of_broker_nodes"] != "3" {
				t.Fatal(c.Resources[0])
			}
		})
	}
}

func TestInventoryMessagingMSKConfiguration(t *testing.T) {
	const id = msgKafka + "configuration/orders/" + msgUUID + "-1"
	c := computeFixture(t, "aws_msk_configuration", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/configurations" {
			t.Fatal("unexpected configuration read")
		}
		if r.URL.Query().Get("nextToken") == "" {
			return discoveryXML(200, `{"configurations":[],"nextToken":"more"}`)
		}
		return discoveryXML(200, `{"configurations":[{"arn":"`+id+`","name":"orders","latestRevision":{"revision":3,"description":"private-response"}}]}`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != id || c.Resources[0].Config["latest_revision"] != "3" {
		t.Fatal(c)
	}
}
