// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"crypto/sha256"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_cloudfront_function", "cloudfront:ListFunctions", inventoryEdgeParts)
	registerInventory("aws_cloudfront_key_group", "cloudfront:ListKeyGroups", inventoryEdgeParts)
	registerInventory("aws_cloudfront_key_value_store", "cloudfront:ListKeyValueStores", inventoryEdgeParts)
	registerInventory("aws_cloudfront_monitoring_subscription", "cloudfront:ListDistributions", inventoryEdgeMonitoring)
	registerInventory("aws_cloudfront_public_key", "cloudfront:ListPublicKeys", inventoryEdgeParts)
	registerInventory("aws_cloudfront_realtime_log_config", "cloudfront:ListRealtimeLogConfigs", inventoryEdgeParts)
	registerInventory("aws_iam_saml_provider", "iam:ListSAMLProviders", inventorySAMLProviders)
}

// edgeScope adds the objects of one collection. CloudFront reports no owner for
// some of them. An ARN must name exactly this object.
type edgeScope struct {
	c                  *inventory.Collection
	partition, account string
	seen               identitySeen
}

// owner returns the account of an object that no earlier row had. An invalid or
// repeated object makes the collection incomplete.
func (s edgeScope) owner(id, raw *string, resource string) (string, bool) {
	ref, err := arn.Parse(aws.ToString(raw))
	if !identityID(s.c.Type, aws.ToString(id)) || resource != "" && (err != nil || ref.Partition != s.partition || ref.Service != "cloudfront" || ref.Region != "" || ref.Resource != resource || !accountNumber.MatchString(ref.AccountID)) {
		s.c.Status = inventory.Incomplete
		return "", false
	}
	return ref.AccountID, !s.seen.duplicate(s.c, *id)
}

func (s edgeScope) add(id, name, raw *string, resource string, config map[string]string) *inventory.Resource {
	owner, ok := s.owner(id, raw, resource)
	if !ok {
		return nil
	}
	key := *id
	if resource != "" {
		return addObservation(s.c, s.account, key, aws.ToString(name), owner, false, config)
	}
	s.c.Resources = append(s.c.Resources, inventory.Resource{ID: key, Name: aws.ToString(name), Ownership: "unknown", Evidence: []string{inventory.OwnerUnverified}, Config: config})
	return &s.c.Resources[len(s.c.Resources)-1]
}

func inventoryEdgeParts(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*cloudfrontSDKReader)(cloudfront.NewFromConfig(cfg))
	s := edgeScope{c, inventory.AWSPartition(cfg.Region), account, identitySeen{}}
	count := func(items int, quantity *int32) {
		if !edgeItems(items, quantity) {
			c.Status = inventory.Incomplete
		}
	}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		switch c.Type {
		case "aws_cloudfront_function":
			// Every function has a development stage. The list has no code.
			out, err := client.ListFunctions(ctx, &cloudfront.ListFunctionsInput{Marker: token, Stage: types.FunctionStageDevelopment})
			if err != nil {
				return nil, err
			}
			if out.FunctionList == nil {
				return nil, errEdgeMetadata
			}
			count(len(out.FunctionList.Items), out.FunctionList.Quantity)
			for i := range out.FunctionList.Items {
				v := &out.FunctionList.Items[i]
				if v.FunctionConfig == nil || v.FunctionMetadata == nil {
					c.Status = inventory.Incomplete
					continue
				}
				config := map[string]string{"key_value_store_count": "0"}
				edgeFields(config, "runtime", string(v.FunctionConfig.Runtime))
				edgeFields(config, "status", aws.ToString(v.Status))
				r := s.add(v.Name, v.Name, v.FunctionMetadata.FunctionARN, "function/"+aws.ToString(v.Name), config)
				if stores := v.FunctionConfig.KeyValueStoreAssociations; r != nil && stores != nil {
					count(len(stores.Items), stores.Quantity)
					config["key_value_store_count"] = strconv.Itoa(len(stores.Items))
					for _, store := range stores.Items {
						// A function can only use the stores of its account.
						ref, err := arn.Parse(aws.ToString(store.KeyValueStoreARN))
						id, ok := strings.CutPrefix(ref.Resource, "key-value-store/")
						if err != nil || !ok || ref.Partition != s.partition || ref.Service != "cloudfront" || ref.Region != "" || ref.AccountID != account || !identityID("aws_cloudfront_key_value_store", id) {
							c.Status = inventory.Incomplete
							continue
						}
						r.Links = append(r.Links, inventory.Link{Relation: "key_value_store", Type: "aws_cloudfront_key_value_store", ID: id, Region: "global"})
					}
				}
			}
			return out.FunctionList.NextMarker, nil
		case "aws_cloudfront_key_group":
			out, err := client.ListKeyGroups(ctx, &cloudfront.ListKeyGroupsInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if out.KeyGroupList == nil {
				return nil, errEdgeMetadata
			}
			count(len(out.KeyGroupList.Items), out.KeyGroupList.Quantity)
			for _, item := range out.KeyGroupList.Items {
				if item.KeyGroup == nil || item.KeyGroup.KeyGroupConfig == nil {
					c.Status = inventory.Incomplete
					continue
				}
				v := item.KeyGroup.KeyGroupConfig
				r := s.add(item.KeyGroup.Id, v.Name, nil, "", map[string]string{"key_count": strconv.Itoa(len(v.Items))})
				for _, id := range v.Items {
					if !identityID("aws_cloudfront_public_key", id) {
						c.Status = inventory.Incomplete
					} else if r != nil {
						r.Links = append(r.Links, inventory.Link{Relation: "public_key", Type: "aws_cloudfront_public_key", ID: id, Region: "global"})
					}
				}
			}
			return out.KeyGroupList.NextMarker, nil
		case "aws_cloudfront_key_value_store":
			out, err := client.ListKeyValueStores(ctx, &cloudfront.ListKeyValueStoresInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if out.KeyValueStoreList == nil {
				return nil, errEdgeMetadata
			}
			count(len(out.KeyValueStoreList.Items), out.KeyValueStoreList.Quantity)
			for i := range out.KeyValueStoreList.Items {
				v := &out.KeyValueStoreList.Items[i]
				config := map[string]string{}
				edgeFields(config, "status", aws.ToString(v.Status))
				s.add(v.Id, v.Name, v.ARN, "key-value-store/"+aws.ToString(v.Id), config)
			}
			return out.KeyValueStoreList.NextMarker, nil
		case "aws_cloudfront_public_key":
			out, err := client.ListPublicKeys(ctx, &cloudfront.ListPublicKeysInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if out.PublicKeyList == nil {
				return nil, errEdgeMetadata
			}
			count(len(out.PublicKeyList.Items), out.PublicKeyList.Quantity)
			for i := range out.PublicKeyList.Items {
				v := &out.PublicKeyList.Items[i]
				config := map[string]string{}
				fingerprint := keyFingerprint(aws.ToString(v.EncodedKey))
				if fingerprint == "" {
					c.Status = inventory.Incomplete
				}
				edgeFields(config, "key_fingerprint", fingerprint)
				s.add(v.Id, v.Name, nil, "", config)
			}
			return out.PublicKeyList.NextMarker, nil
		case "aws_cloudfront_realtime_log_config":
			out, err := client.ListRealtimeLogConfigs(ctx, &cloudfront.ListRealtimeLogConfigsInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if out.RealtimeLogConfigs == nil || out.RealtimeLogConfigs.IsTruncated == nil {
				return nil, errEdgeMetadata
			}
			for i := range out.RealtimeLogConfigs.Items {
				s.realtimeLog(&out.RealtimeLogConfigs.Items[i])
			}
			return identityMarker(out.RealtimeLogConfigs.NextMarker, *out.RealtimeLogConfigs.IsTruncated)
		}
		return nil, errEdgeMetadata
	})
}

func (s edgeScope) realtimeLog(v *types.RealtimeLogConfig) {
	config := map[string]string{"endpoint_count": strconv.Itoa(len(v.EndPoints))}
	dataInt(config, "sampling_rate", v.SamplingRate, false)
	edgeFields(config, "fields", dataSet(v.Fields))
	r := s.add(v.ARN, v.Name, v.ARN, "realtime-log-config/"+aws.ToString(v.Name), config)
	if r == nil {
		return
	}
	for _, endpoint := range v.EndPoints {
		if endpoint.KinesisStreamConfig == nil {
			s.c.Status = inventory.Incomplete
			continue
		}
		stream := aws.ToString(endpoint.KinesisStreamConfig.StreamARN)
		ref, err := arn.Parse(stream)
		if err != nil || !identityID("aws_kinesis_stream", stream) || ref.Partition != s.partition || inventory.AWSPartition(ref.Region) != s.partition {
			s.c.Status = inventory.Incomplete
			continue
		}
		r.Links = append(r.Links, inventory.Link{Relation: "stream", Type: "aws_kinesis_stream", ID: stream, Account: ref.AccountID, Region: ref.Region})
		role, err := arn.Parse(aws.ToString(endpoint.KinesisStreamConfig.RoleARN))
		name := identityRoleName(role, s.partition)
		if err != nil || name == "" {
			s.c.Status = inventory.Incomplete
			continue
		}
		r.Links = append(r.Links, inventory.Link{Relation: "role", Type: "aws_iam_role", ID: name, Account: role.AccountID, Region: "global"})
	}
}

// keyFingerprint compares keys without regard to their line breaks.
func keyFingerprint(encoded string) string {
	block, _ := pem.Decode([]byte(encoded))
	if block == nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(block.Bytes))
}

// A distribution without a subscription has the standard metrics. Unlike the
// distribution reader, this one also visits those that only serve tenants.
func inventoryEdgeMonitoring(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*cloudfrontSDKReader)(cloudfront.NewFromConfig(cfg))
	s := edgeScope{c, inventory.AWSPartition(cfg.Region), account, identitySeen{}}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		out, err := client.ListDistributions(ctx, &cloudfront.ListDistributionsInput{Marker: token})
		if err != nil {
			return nil, err
		}
		list := out.DistributionList
		if list == nil || list.IsTruncated == nil || len(list.Items) == 0 && !edgeItems(0, list.Quantity) {
			return nil, errEdgeMetadata
		}
		for i := range list.Items {
			d := &list.Items[i]
			// Check the distribution first: an answer that it has no
			// subscription proves nothing about an invalid one.
			owner, ok := s.owner(d.Id, d.ARN, "distribution/"+aws.ToString(d.Id))
			if !ok {
				continue
			}
			status, err := monitoringStatus(ctx, client, d.Id)
			if err != nil {
				if err := sharedChildError(c, err); err != nil {
					return nil, err
				}
				continue
			}
			if status == "" {
				continue
			}
			r := addObservation(c, account, *d.Id, "", owner, false, map[string]string{"realtime_metrics_subscription_status": status})
			if d.ConnectionMode != types.ConnectionModeTenantOnly {
				computeLinks(r, "distribution", "aws_cloudfront_distribution", r.ID)
			}
		}
		return identityMarker(list.NextMarker, *list.IsTruncated)
	})
}

// monitoringStatus returns nothing if there is no subscription.
func monitoringStatus(ctx context.Context, client *cloudfrontSDKReader, id *string) (string, error) {
	out, err := client.GetMonitoringSubscription(ctx, &cloudfront.GetMonitoringSubscriptionInput{DistributionId: id})
	if err != nil {
		var missing *types.NoSuchMonitoringSubscription
		if errors.As(err, &missing) {
			err = nil
		}
		return "", err
	}
	if out.MonitoringSubscription == nil || out.MonitoringSubscription.RealtimeMetricsSubscriptionConfig == nil || out.MonitoringSubscription.RealtimeMetricsSubscriptionConfig.RealtimeMetricsSubscriptionStatus == "" {
		return "", errEdgeMetadata
	}
	return string(out.MonitoringSubscription.RealtimeMetricsSubscriptionConfig.RealtimeMetricsSubscriptionStatus), nil
}

func inventorySAMLProviders(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	out, err := (*iamSDKReader)(iam.NewFromConfig(cfg)).ListSAMLProviders(ctx, &iam.ListSAMLProvidersInput{})
	if err != nil {
		return err
	}
	if out.SAMLProviderList == nil {
		return errIdentityMetadata
	}
	seen := identitySeen{}
	for _, v := range out.SAMLProviderList {
		id := aws.ToString(v.Arn)
		ref, err := arn.Parse(id)
		if err != nil || !identityID(c.Type, id) || ref.Partition != inventory.AWSPartition(cfg.Region) || ref.AccountID != account {
			c.Status = inventory.Incomplete
			continue
		}
		if seen.duplicate(c, id) {
			continue
		}
		config := map[string]string{}
		if v.ValidUntil != nil {
			config["valid_until"] = v.ValidUntil.UTC().Format(time.RFC3339)
		}
		// Identity Center creates, updates and deletes the providers that it names so.
		name := strings.TrimPrefix(ref.Resource, "saml-provider/")
		addObservation(c, account, id, name, account, strings.HasPrefix(name, "AWSSSO_"), config)
	}
	return nil
}
