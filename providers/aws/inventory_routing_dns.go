// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	dns "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

func init() {
	registerInventory(route53HealthCheckResourceType, "route53:ListHealthChecks", readRoutingHealthChecks)
	registerInventory(route53QueryLogResourceType, "route53:ListQueryLoggingConfigs", readRoutingQueryLogs)
	registerInventory(route53DelegationSetResourceType, "route53:ListReusableDelegationSets", readRoutingDelegationSets)
}

func readRoutingHealthChecks(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*route53SDKReader)(route53.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(marker *string) (*string, error) {
		p, err := client.ListHealthChecks(ctx, &route53.ListHealthChecksInput{Marker: marker})
		if err != nil {
			return nil, err
		}
		if p.HealthChecks == nil || p.IsTruncated != (aws.ToString(p.NextMarker) != "") {
			return nil, errors.New("invalid Route 53 health check page")
		}
		for i := range p.HealthChecks {
			h := &p.HealthChecks[i]
			check := h.HealthCheckConfig
			if check == nil || check.Type == "" {
				c.Status = inventory.Incomplete
				continue
			}
			item := networkItem(c, account, aws.ToString(h.Id), account, h.LinkedService != nil, map[string]string{"type": string(check.Type)})
			if item == nil {
				continue
			}
			dataBool(item.Config, "disabled", check.Disabled)
			routingHealthFields(item.Config, check)
			for _, child := range check.ChildHealthChecks {
				routingTarget(c, item, "child", route53HealthCheckResourceType, child, account, "global")
			}
		}
		return p.NextMarker, nil
	})
}

// Addresses, paths and search strings stay out. Checks that follow other
// checks, an alarm or a routing control never probe an endpoint themselves.
func routingHealthFields(config map[string]string, check *dns.HealthCheckConfig) {
	derived := false
	switch check.Type {
	case dns.HealthCheckTypeCalculated, dns.HealthCheckTypeCloudwatchMetric, dns.HealthCheckTypeRecoveryControl:
		derived = true
	}
	dataInt(config, "failure_threshold", check.FailureThreshold, derived)
	dataInt(config, "request_interval", check.RequestInterval, derived)
	dataInt(config, "port", check.Port, derived)
	dataBool(config, "inverted", check.Inverted)
}

var routingLogGroupName = lazyregexp.New(`^[a-zA-Z0-9._/#-]{1,512}$`)

func readRoutingQueryLogs(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*route53SDKReader)(route53.NewFromConfig(cfg))
	partition := inventory.AWSPartition(cfg.Region)
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListQueryLoggingConfigs(ctx, &route53.ListQueryLoggingConfigsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.QueryLoggingConfigs == nil {
			c.Status = inventory.Incomplete
		}
		for _, q := range p.QueryLoggingConfigs {
			item := networkItem(c, account, aws.ToString(q.Id), account, false, nil)
			if item == nil {
				continue
			}
			routingTarget(c, item, "zone", route53ZoneResourceType, cleanZoneID(aws.ToString(q.HostedZoneId)), account, "global")
			a, err := arn.Parse(aws.ToString(q.CloudWatchLogsLogGroupArn))
			name, ok := strings.CutPrefix(strings.TrimSuffix(a.Resource, ":*"), "log-group:")
			if err != nil || a.Service != "logs" || a.Partition != partition || inventory.AWSPartition(a.Region) != partition || !networkAccount(a.AccountID) || !ok || !routingLogGroupName.MatchString(name) {
				c.Status = inventory.Incomplete
				continue
			}
			item.Links = append(item.Links, inventory.Link{Relation: "destination", Type: "aws_cloudwatch_log_group", ID: name, Account: a.AccountID, Region: a.Region})
		}
		return p.NextToken, nil
	})
}

func readRoutingDelegationSets(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*route53SDKReader)(route53.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(marker *string) (*string, error) {
		p, err := client.ListReusableDelegationSets(ctx, &route53.ListReusableDelegationSetsInput{Marker: marker})
		if err != nil {
			return nil, err
		}
		if p.DelegationSets == nil || p.IsTruncated != (aws.ToString(p.NextMarker) != "") {
			return nil, errors.New("invalid Route 53 delegation set page")
		}
		for _, d := range p.DelegationSets {
			if len(d.NameServers) == 0 {
				c.Status = inventory.Incomplete
				continue
			}
			networkItem(c, account, cleanDelegationSetID(aws.ToString(d.Id)), account, false, map[string]string{"name_server_count": strconv.Itoa(len(d.NameServers))})
		}
		return p.NextMarker, nil
	})
}
