// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/pubsub/v1"
)

const (
	pubsubTopic        = "pubsub_topic"
	pubsubSubscription = "pubsub_subscription"
)

type PubsubGenerator struct {
	GCPService
}

func (g *PubsubGenerator) InitResources() error {
	ctx := context.Background()
	svc, err := pubsub.NewService(ctx)
	if err != nil {
		return err
	}
	return g.loadPubsub(ctx, svc, g.GetArgs()["project"].(string))
}

func (g *PubsubGenerator) loadPubsub(ctx context.Context, svc *pubsub.Service, project string) error {
	var resources []terraformutils.Resource
	root := "projects/" + project
	add := func(kind, collection, path string) error {
		name, ok := strings.CutPrefix(path, root+"/"+collection+"/")
		if !ok || !resourceSegment(name) {
			return errors.New("pubsub: invalid resource identity")
		}
		id := name
		if kind == pubsubTopic {
			id = project + "/" + name
		}
		resources = append(resources, terraformutils.NewResource(id, path, "google_"+kind, g.ProviderName,
			map[string]string{"name": name, "project": project}, nil, nil))
		return nil
	}
	if g.selects(pubsubSubscription, pubsubTopic) {
		subscriptions := svc.Projects.Subscriptions
		visit := func(sub *pubsub.Subscription) error {
			if sub.Detached || sub.Topic == "_deleted-topic_" || sub.State == "RESOURCE_ERROR" || sub.AnalyticsHubSubscriptionInfo != nil {
				return nil
			}
			if sub.PushConfig != nil && !safePushEndpoint(sub.PushConfig.PushEndpoint) {
				return nil
			}
			return add(pubsubSubscription, "subscriptions", sub.Name)
		}
		if names := g.exactNames(pubsubSubscription, "", "name"); names != nil {
			for _, name := range names {
				path := root + "/subscriptions/" + name
				sub, err := subscriptions.Get(path).Context(ctx).Do()
				if err != nil {
					return fmt.Errorf("get pubsub subscription: %w", err)
				}
				if sub.Name != path {
					return errors.New("pubsub: unexpected subscription identity")
				}
				if err := visit(sub); err != nil {
					return err
				}
			}
		} else if err := subscriptions.List(root).Pages(ctx, func(page *pubsub.ListSubscriptionsResponse) error {
			for _, sub := range page.Subscriptions {
				if err := visit(sub); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return fmt.Errorf("list pubsub subscriptions: %w", err)
		}
	}
	if g.selects(pubsubTopic, pubsubSubscription) {
		topics := svc.Projects.Topics
		visit := func(topic *pubsub.Topic) error {
			if topic.State == "INGESTION_RESOURCE_ERROR" {
				return nil
			}
			return add(pubsubTopic, "topics", topic.Name)
		}
		if names := g.exactNames(pubsubTopic, project+"/", "name"); names != nil {
			for _, name := range names {
				path := root + "/topics/" + name
				topic, err := topics.Get(path).Context(ctx).Do()
				if err != nil {
					return fmt.Errorf("get pubsub topic: %w", err)
				}
				if topic.Name != path {
					return errors.New("pubsub: unexpected topic identity")
				}
				if err := visit(topic); err != nil {
					return err
				}
			}
		} else if err := topics.List(root).Pages(ctx, func(page *pubsub.ListTopicsResponse) error {
			for _, topic := range page.Topics {
				if err := visit(topic); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return fmt.Errorf("list pubsub topics: %w", err)
		}
	}
	g.Resources = resources
	return nil
}

func safePushEndpoint(endpoint string) bool {
	if endpoint == "" {
		return true // pull subscription
	}
	u, err := url.Parse(endpoint)
	return err == nil && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

func (g *PubsubGenerator) PostConvertHook() error {
	topics := make(map[string]string)
	for _, r := range g.Resources {
		if r.InstanceInfo.Type == "google_"+pubsubTopic {
			attrs := r.InstanceState.Attributes
			topics["projects/"+attrs["project"]+"/topics/"+attrs["name"]] = r.ResourceName
		}
	}
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "google_"+pubsubSubscription {
			continue
		}
		attrs := r.InstanceState.Attributes
		if !safePushEndpoint(attrs["push_config.0.push_endpoint"]) {
			return errors.New("pubsub: push endpoint may contain credentials")
		}
		if label, ok := topics[attrs["topic"]]; ok {
			r.Item["topic"] = "${google_pubsub_topic." + label + ".name}"
		}
	}
	return nil
}
