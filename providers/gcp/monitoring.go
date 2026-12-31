// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/googleapis/gax-go/v2"

	"google.golang.org/api/iterator"

	monitoring "cloud.google.com/go/monitoring/apiv3" //nolint
	"cloud.google.com/go/monitoring/apiv3/v2/monitoringpb"
)

var monitoringAllowEmptyValues = []string{}

var monitoringAdditionalFields = map[string]interface{}{}

type MonitoringGenerator struct {
	GCPService
}

func (g *MonitoringGenerator) loadAlerts(ctx context.Context, project string) error {
	client, err := monitoring.NewAlertPolicyClient(ctx)
	if err != nil {
		return err
	}

	req := &monitoringpb.ListAlertPoliciesRequest{
		Name: "projects/" + project,
	}

	alertIterator := client.ListAlertPolicies(ctx, req, grpcRetry(ctx), gax.WithTimeout(callTimeout))

	for {
		alert, err := alertIterator.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return fmt.Errorf("list GCP monitoring alert policies: %w", err)
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			alert.Name,
			alert.Name,
			"google_monitoring_alert_policy",
			g.ProviderName,
			map[string]string{
				"name":    alert.Name,
				"project": project,
			},
			monitoringAllowEmptyValues,
			monitoringAdditionalFields,
		))
	}
	return nil
}

func (g *MonitoringGenerator) loadGroups(ctx context.Context, project string) error {
	client, err := monitoring.NewGroupClient(ctx)
	if err != nil {
		return err
	}

	req := &monitoringpb.ListGroupsRequest{
		Name: "projects/" + project,
	}

	groupsIterator := client.ListGroups(ctx, req, grpcRetry(ctx), gax.WithTimeout(callTimeout))
	for {
		group, err := groupsIterator.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return fmt.Errorf("list GCP monitoring groups: %w", err)
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			group.Name,
			group.Name,
			"google_monitoring_group",
			g.ProviderName,
			map[string]string{
				"name":    group.Name,
				"project": project,
			},
			monitoringAllowEmptyValues,
			monitoringAdditionalFields,
		))
	}
	return nil
}

func (g *MonitoringGenerator) loadNotificationChannel(ctx context.Context, project string) error {
	client, err := monitoring.NewNotificationChannelClient(ctx)
	if err != nil {
		return err
	}

	req := &monitoringpb.ListNotificationChannelsRequest{
		Name: "projects/" + project,
	}

	notificationChannelIterator := client.ListNotificationChannels(ctx, req, grpcRetry(ctx), gax.WithTimeout(callTimeout))
	for {
		notificationChannel, err := notificationChannelIterator.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return fmt.Errorf("list GCP monitoring notification channels: %w", err)
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			notificationChannel.Name,
			notificationChannel.Name,
			"google_monitoring_notification_channel",
			g.ProviderName,
			map[string]string{
				"name":    notificationChannel.Name,
				"project": project,
			},
			monitoringAllowEmptyValues,
			monitoringAdditionalFields,
		))
	}
	return nil
}
func (g *MonitoringGenerator) loadUptimeCheck(ctx context.Context, project string) error {
	client, err := monitoring.NewUptimeCheckClient(ctx)
	if err != nil {
		return err
	}

	req := &monitoringpb.ListUptimeCheckConfigsRequest{
		Parent: "projects/" + project,
	}

	uptimeCheckConfigsIterator := client.ListUptimeCheckConfigs(ctx, req, grpcRetry(ctx), gax.WithTimeout(callTimeout))
	for {
		uptimeCheckConfigs, err := uptimeCheckConfigsIterator.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return fmt.Errorf("list GCP monitoring uptime check configs: %w", err)
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			uptimeCheckConfigs.Name,
			uptimeCheckConfigs.Name,
			"google_monitoring_uptime_check_config",
			g.ProviderName,
			map[string]string{
				"name":    uptimeCheckConfigs.Name,
				"project": project,
			},
			monitoringAllowEmptyValues,
			monitoringAdditionalFields,
		))
	}
	return nil
}

// Generate TerraformResources from GCP API,
// from each alert  create 1 TerraformResource
// Need alert name as ID for terraform resource
func (g *MonitoringGenerator) InitResources() error {
	project := g.GetArgs()["project"].(string)
	ctx := g.context()

	if err := g.loadAlerts(ctx, project); err != nil {
		return err
	}

	if err := g.loadGroups(ctx, project); err != nil {
		return err
	}

	if err := g.loadNotificationChannel(ctx, project); err != nil {
		return err
	}

	if err := g.loadUptimeCheck(ctx, project); err != nil {
		return err
	}

	return nil
}
