// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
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
	ctx := g.context()
	options, err := restRetries(ctx, pubsubAPI)
	if err != nil {
		return err
	}
	svc, err := pubsub.NewService(ctx, options...)
	if err != nil {
		return err
	}
	return g.loadPubsub(ctx, svc, g.GetArgs()["project"].(string))
}

func (g *PubsubGenerator) loadPubsub(ctx context.Context, svc *pubsub.Service, project string) error {
	var resources []terraformutils.Resource
	root := "projects/" + project
	resourceName := func(collection, path string) (string, error) {
		name, ok := strings.CutPrefix(path, root+"/"+collection+"/")
		if !ok || !resourceSegment(name) {
			return "", errors.New("pubsub: invalid resource identity")
		}
		return name, nil
	}
	add := func(kind, id, name, path string, labels map[string]string) {
		resources = append(resources, terraformutils.NewResource(id, path, "google_"+kind, g.ProviderName,
			seedLabels(map[string]string{"name": name, "project": project}, labels), []string{"labels."}, nil))
	}
	// A delivery or ingestion error does not alter the configuration that the
	// provider reads, so error states are imported like active ones.
	if g.selects(pubsubSubscription, pubsubTopic) {
		subscriptions := svc.Projects.Subscriptions
		visit := func(sub *pubsub.Subscription) error {
			name, err := resourceName("subscriptions", sub.Name)
			if err != nil || !g.selected(pubsubSubscription, name, "name", name) {
				return err
			}
			reason, detail := importreport.ReasonDeleted, ""
			switch {
			case sub.AnalyticsHubSubscriptionInfo != nil:
				reason, detail = importreport.ReasonOwnership, "owned by Analytics Hub"
			case sub.Detached:
				detail = "detached from its topic"
			case sub.Topic == "_deleted-topic_":
				detail = "its topic was deleted"
			case sub.PushConfig != nil && !safePushEndpoint(sub.PushConfig.PushEndpoint):
				reason, detail = importreport.ReasonCredential, "its push endpoint may contain credentials"
			}
			if detail != "" {
				return g.ineligible(reason, pubsubSubscription, name, detail, g.typed(pubsubSubscription, "id", "name"))
			}
			add(pubsubSubscription, name, name, sub.Name, sub.Labels)
			return nil
		}
		if names := g.exactNames(pubsubSubscription, "", "name"); names != nil {
			for _, name := range names {
				path := root + "/subscriptions/" + name
				sub, err := subscriptions.Get(path).Context(ctx).Do()
				if err != nil {
					if g.absent(pubsubSubscription, "", name, err) {
						continue
					}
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
			name, err := resourceName("topics", topic.Name)
			if err != nil {
				return err
			}
			if id := project + "/" + name; g.selected(pubsubTopic, id, "name", name) {
				add(pubsubTopic, id, name, topic.Name, topic.Labels)
			}
			return nil
		}
		if names := g.exactNames(pubsubTopic, project+"/", "name"); names != nil {
			for _, name := range names {
				path := root + "/topics/" + name
				topic, err := topics.Get(path).Context(ctx).Do()
				if err != nil {
					if g.absent(pubsubTopic, project+"/", name, err) {
						continue
					}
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
