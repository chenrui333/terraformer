// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

// These fields have different types on unrelated resources. Decode them only
// for the audited projections, never into the general state reader.
type parts struct {
	Cluster     string `json:"cluster_name"`
	Association string `json:"association_id"`
	PodARN      string `json:"association_arn"`
	Group       string `json:"autoscaling_group_name"`
	Action      string `json:"scheduled_action_name"`
	Family      string `json:"family"`
	Revision    int    `json:"revision"`
	TrackLatest bool   `json:"track_latest"`
	Bucket      string `json:"bucket"`
	Expected    string `json:"expected_bucket_owner"`
	Table       string `json:"transit_gateway_route_table_id"`
	Attachment  string `json:"transit_gateway_attachment_id"`
	Destination string `json:"destination_cidr_block"`
	Role        string `json:"role"`
	User        string `json:"user"`
	IAMGroup    string `json:"group"`
	Policy      string `json:"policy_arn"`
	Share       string `json:"resource_share_arn"`
	Principal   string `json:"principal"`
	Resource    string `json:"resource_arn"`
	Path        string `json:"path"`
	Zone        string `json:"zone_id"`
	FQDN        string `json:"fqdn"`
	Type        string `json:"type"`
	Set         string `json:"set_identifier"`
	URL         string `json:"url"`
	Bus         string `json:"event_bus_name"`
	TargetGroup string `json:"target_group_arn"`
	Target      string `json:"target_id"`
	Port        int    `json:"port"`
	TargetZone  string `json:"availability_zone"`
	QUIC        string `json:"quic_server_id"`
	Service     string `json:"vpc_endpoint_service_id"`
	Grantee     string `json:"principal_arn"`
	Function    string `json:"function_arn"`
	Named       string `json:"function_name"`
	PolicyTable string `json:"transit_gateway_policy_table_id"`
	PrefixList  string `json:"prefix_list_id"`
	RuleGroup   string `json:"firewall_rule_group_id"`
	DomainList  string `json:"firewall_domain_list_id"`
	Threat      string `json:"firewall_threat_protection_id"`
	Vault       string `json:"backup_vault_name"`
	VaultARN    string `json:"backup_vault_arn"`
	Edge        string `json:"distribution_id"`
	Proxy       string `json:"db_proxy_name"`
	Qualifier   string `json:"qualifier"`
	Namespace   string `json:"service_namespace"`
	Scaled      string `json:"resource_id"`
	Dimension   string `json:"scalable_dimension"`
	SubnetGroup string `json:"replication_subnet_group_arn"`
}

// ProvesAbsence reports whether a complete scan shows every resource of a type.
func ProvesAbsence(typ string) bool { return !positiveMatchOnly(typ) }

// Complete means the collector finished, not that every variant retained
// by provider refresh was observable. This also applies to older snapshots.
//
//go:noinline
func positiveMatchOnly(typ string) bool {
	if spec, _ := inventory.Lookup(typ); spec.Partial {
		return true
	}
	switch typ {
	case "aws_sns_topic_subscription":
		// PendingConfirmation hides ARNs already returned to the provider.
		return true
	case "aws_ec2_fleet":
		// DescribeFleets without IDs omits instant fleets. See listedFleet.
		return true
	case "aws_s3_bucket_versioning", "aws_s3_bucket_server_side_encryption_configuration", "aws_s3_bucket_policy", "aws_s3_bucket_lifecycle_configuration",
		"aws_s3_bucket_notification", "aws_s3_bucket_logging", "aws_s3_bucket_cors_configuration", "aws_s3_bucket_object_lock_configuration":
		// ListBuckets excludes directory buckets. Never-versioned buckets
		// have no observation even though the provider retains Disabled.
		return true
	case "aws_s3_access_point":
		// Access points for directory buckets have a separate list.
		return true
	case "aws_ram_principal_association", "aws_ram_resource_association":
		// Only ASSOCIATED members of active standard shares are listed.
		return true
	case "aws_lb_target_group_attachment":
		// Draining targets are filtered. The provider can still record one,
		// or a zone that differs from the observed zone.
		return true
	case "aws_vpc_endpoint_service_allowed_principal":
		// Only available services are read.
		return true
	case "aws_ec2_transit_gateway_route", "aws_ec2_transit_gateway_route_table_propagation":
		// Prefix-list expansions and announcements are filtered before
		// collection. The provider's two-part lookup has no such filter.
		return true
	}
	return false
}

// listedFleet reports whether a complete scan would show this fleet if it still
// existed. Only instant fleets are missing from the list, whatever their state.
func listedFleet(raw []byte) bool {
	var projection struct {
		Attributes struct {
			Type string `json:"type"`
		} `json:"attributes"`
	}
	if json.Unmarshal(raw, &projection) != nil {
		return false
	}
	return projection.Attributes.Type == "maintain" || projection.Attributes.Type == "request"
}

const conflict = ambiguousOwnership("conflicting composite identity or scope")

// Return an empty key for a projection we cannot prove. A conflict, unlike
// missing evidence, invalidates the review even for a mapped foreign alias.
func (i *instance) stateKey(raw []byte, typ string, s scope, partition *string) (string, error) {
	id, arn := i.Attributes.ID, i.Attributes.ARN
	switch typ {
	case "aws_kms_alias":
		if conflicts(i.Identity.Name, id) || conflicts(i.Attributes.Name, id) || conflicts(arn, "arn:"+inventory.AWSPartition(s.Region)+":kms:"+s.Region+":"+s.Account+":"+id) {
			return "", conflict
		}
		return id, nil
	case "aws_iam_policy", "aws_route53_zone":
		if !validID(typ, id) {
			return "", nil
		}
	case "aws_cloudfront_function", "aws_cloudfront_key_value_store", "aws_route53_resolver_firewall_domain_list",
		"aws_route53_resolver_dnssec_config", "aws_ec2_transit_gateway_policy_table",
		"aws_route53_resolver_firewall_rule_group", "aws_route53_resolver_query_log_config",
		"aws_docdb_cluster", "aws_docdb_cluster_instance", "aws_neptune_cluster", "aws_neptune_cluster_instance", "aws_redshift_cluster",
		"aws_db_proxy", "aws_db_proxy_endpoint", "aws_lambda_event_source_mapping":
		return i.settingKey(typ, arn, s, partition)
	case "aws_eks_pod_identity_association", "aws_autoscaling_schedule", "aws_ecs_task_definition",
		"aws_s3_bucket_versioning", "aws_s3_bucket_server_side_encryption_configuration", "aws_s3_bucket_lifecycle_configuration",
		"aws_s3_bucket_logging", "aws_s3_bucket_cors_configuration", "aws_s3_bucket_object_lock_configuration",
		"aws_s3_bucket_accelerate_configuration", "aws_s3_bucket_request_payment_configuration", "aws_s3_bucket_website_configuration",
		"aws_s3_bucket_analytics_configuration", "aws_s3_bucket_intelligent_tiering_configuration", "aws_s3_bucket_inventory", "aws_s3_bucket_metric",
		"aws_lambda_function_event_invoke_config", "aws_lambda_provisioned_concurrency_config",
		"aws_ec2_transit_gateway_policy_table_association", "aws_ec2_transit_gateway_prefix_list_reference", "aws_route53_resolver_firewall_rule",
		"aws_backup_vault_policy", "aws_backup_vault_notifications", "aws_cloudfront_monitoring_subscription", "aws_db_proxy_default_target_group",
		"aws_ec2_transit_gateway_route", "aws_ec2_transit_gateway_route_table_association", "aws_ec2_transit_gateway_route_table_propagation",
		"aws_iam_role_policy_attachment", "aws_iam_user_policy_attachment", "aws_iam_group_policy_attachment",
		"aws_ram_principal_association", "aws_ram_resource_association", "aws_route53_record",
		"aws_sqs_queue", "aws_cloudwatch_event_rule", "aws_autoscaling_policy",
		"aws_lb_target_group_attachment", "aws_vpc_endpoint_service_allowed_principal",
		"aws_lambda_function_url", "aws_ecs_cluster_capacity_providers",
		"aws_appautoscaling_target", "aws_appautoscaling_policy", "aws_dms_replication_subnet_group":
	default:
		return i.directKey(typ, s)
	}
	var projection struct {
		Attributes parts `json:"attributes"`
		Identity   parts `json:"identity"`
	}
	if decodeStrict(raw, &projection) != nil {
		return "", unsupportedState("invalid composite state instance")
	}
	a, p := &projection.Attributes, &projection.Identity
	switch typ {
	case "aws_sqs_queue":
		return i.queueKey(a.URL, p.URL, s)
	case "aws_cloudwatch_event_rule":
		return i.ruleKey(a.Bus, s)
	case "aws_autoscaling_policy":
		return i.scalingPolicyKey(a.Group, p.Group, s)
	case "aws_lb_target_group_attachment":
		return i.registrationKey(a, p, s, partition)
	case "aws_lambda_function_url":
		return i.functionURLKey(a.Function, a.Qualifier, s)
	case "aws_lambda_function_event_invoke_config":
		return i.functionConfigKey(typ, ":", "/", a.Named, a.Qualifier, s)
	case "aws_lambda_provisioned_concurrency_config":
		return i.functionConfigKey(typ, ",", ",", a.Named, a.Qualifier, s)
	case "aws_s3_bucket_analytics_configuration", "aws_s3_bucket_intelligent_tiering_configuration", "aws_s3_bucket_inventory", "aws_s3_bucket_metric":
		return joinedKey(id, ":", a.Bucket, i.Attributes.Name)
	case "aws_ec2_transit_gateway_policy_table_association":
		return joinedKey(id, "_", a.PolicyTable, a.Attachment)
	case "aws_ec2_transit_gateway_prefix_list_reference":
		return joinedKey(id, "_", a.Table, a.PrefixList)
	case "aws_route53_resolver_firewall_rule":
		// A rule has a domain list or, if it is an advanced one, an ID of its own.
		if a.Threat != "" && a.DomainList != "" {
			return "", conflict
		}
		return joinedKey(id, ":", a.RuleGroup, a.DomainList+a.Threat)
	case "aws_backup_vault_policy", "aws_backup_vault_notifications":
		if conflicts(a.Vault, id) {
			return "", conflict
		}
		return i.settingKey(typ, a.VaultARN, s, partition)
	case "aws_dms_replication_subnet_group":
		return i.settingKey(typ, a.SubnetGroup, s, partition)
	case "aws_cloudfront_monitoring_subscription":
		if conflicts(a.Edge, id) {
			return "", conflict
		}
		return id, nil
	case "aws_db_proxy_default_target_group":
		if conflicts(a.Proxy, id) {
			return "", conflict
		}
		return i.settingKey(typ, arn, s, partition)
	case "aws_appautoscaling_target", "aws_appautoscaling_policy":
		return i.scalingKey(typ, a, p, s)
	case "aws_ecs_cluster_capacity_providers":
		// The importer accepts a cluster ARN and leaves it as the state ID.
		name := strings.TrimPrefix(id, s.arn("ecs")+"cluster/")
		if !validID(typ, name) {
			return "", nil
		}
		if conflicts(a.Cluster, name) {
			return "", conflict
		}
		return name, nil
	case "aws_vpc_endpoint_service_allowed_principal":
		return i.permissionKey(a.Service, a.Grantee)
	case "aws_iam_policy":
		path, name := policyPathName(id)
		if conflicts(a.Path, path) || conflicts(p.Path, path) || conflicts(i.Attributes.Name, name) || conflicts(i.Identity.Name, name) {
			return "", conflict
		}
		return id, nil
	case "aws_route53_zone":
		if conflicts(a.Zone, id) || conflicts(p.Zone, id) || conflicts(arn, "arn:"+*partition+":route53:::hostedzone/"+id) {
			return "", conflict
		}
		return id, nil
	case "aws_eks_pod_identity_association":
		if conflicts(a.Association, id) || conflicts(p.Association, id) || conflicts(p.Cluster, a.Cluster) {
			return "", conflict
		}
		expected := "arn:" + inventory.AWSPartition(s.Region) + ":eks:" + s.Region + ":" + s.Account + ":podidentityassociation/" + a.Cluster + "/" + id
		if conflicts(a.PodARN, expected) || conflicts(arn, expected) {
			return "", conflict
		}
		if a.Association == "" || !validID("aws_eks_cluster", a.Cluster) {
			return "", nil
		}
		return a.Cluster + "," + id, nil
	case "aws_autoscaling_schedule":
		if conflicts(a.Action, id) || conflicts(p.Action, id) || conflicts(p.Group, a.Group) || arn != "" && !strings.HasSuffix(arn, ":autoScalingGroupName/"+a.Group+":scheduledActionName/"+id) {
			return "", conflict
		}
		if a.Group == "" || strings.Count(arn, ":scheduledActionName/") != 1 {
			return "", nil
		}
		return arn, nil
	case "aws_ecs_task_definition":
		if conflicts(a.Family, id) || conflicts(p.Family, id) || p.Revision != 0 && p.Revision != a.Revision {
			return "", conflict
		}
		if a.TrackLatest || a.Revision <= 0 || a.Family == "" || arn == "" {
			return "", nil
		}
		if !strings.HasSuffix(arn, ":task-definition/"+id+":"+strconv.Itoa(a.Revision)) {
			return "", conflict
		}
		return arn, nil
	case "aws_s3_bucket_versioning", "aws_s3_bucket_server_side_encryption_configuration", "aws_s3_bucket_lifecycle_configuration",
		"aws_s3_bucket_logging", "aws_s3_bucket_cors_configuration", "aws_s3_bucket_object_lock_configuration",
		"aws_s3_bucket_accelerate_configuration", "aws_s3_bucket_request_payment_configuration", "aws_s3_bucket_website_configuration":
		bucket, owner, suffix := strings.Cut(id, ",")
		if suffix && owner != s.Account || conflicts(a.Expected, s.Account) || conflicts(p.Expected, s.Account) || conflicts(a.Bucket, bucket) || conflicts(p.Bucket, bucket) {
			return "", conflict
		}
		return bucket, nil
	case "aws_ec2_transit_gateway_route", "aws_ec2_transit_gateway_route_table_association", "aws_ec2_transit_gateway_route_table_propagation":
		table, child, ok := strings.Cut(id, "_")
		if !ok {
			return "", nil
		}
		if conflicts(a.Table, table) || conflicts(p.Table, table) {
			return "", conflict
		}
		if typ == "aws_ec2_transit_gateway_route" {
			if conflicts(a.Destination, child) || conflicts(p.Destination, child) {
				return "", conflict
			}
		} else if conflicts(a.Attachment, child) || conflicts(p.Attachment, child) {
			return "", conflict
		}
		return table + "/" + child, nil
	case "aws_iam_role_policy_attachment", "aws_iam_user_policy_attachment", "aws_iam_group_policy_attachment":
		entity, principal := a.Role, p.Role
		switch typ {
		case "aws_iam_user_policy_attachment":
			entity, principal = a.User, p.User
		case "aws_iam_group_policy_attachment":
			entity, principal = a.IAMGroup, p.IAMGroup
		}
		if conflicts(principal, entity) || conflicts(p.Policy, a.Policy) {
			return "", conflict
		}
		if entity == "" || a.Policy == "" {
			return "", nil
		}
		pair := entity + "/" + a.Policy
		if !s.acceptPolicy(a.Policy, partition) {
			return "", conflict
		}
		if id == pair {
			return pair, nil
		}
		if typ == "aws_iam_group_policy_attachment" {
			suffix, ok := strings.CutPrefix(id, entity+"-")
			if !ok || suffix != a.Policy && !generatedSuffix.MatchString(suffix) {
				return "", conflict
			}
		} else {
			// Older providers also wrote opaque IDs for users and roles.
			// Do not confuse these with a contradictory current import pair.
			if !strings.Contains(id, "/") {
				return "", nil
			}
			return "", conflict
		}
		return pair, nil
	case "aws_ram_principal_association", "aws_ram_resource_association":
		share, member, ok := strings.Cut(id, ",")
		if !ok || member == "" || strings.Contains(member, ",") {
			return "", nil
		}
		resource := typ == "aws_ram_resource_association"
		attr, identity := a.Principal, p.Principal
		if resource {
			attr, identity = a.Resource, p.Resource
		}
		if conflicts(a.Share, share) || conflicts(p.Share, share) || conflicts(attr, member) || conflicts(identity, member) {
			return "", conflict
		}
		if !resource && accountPattern.MatchString(member) {
			if member == s.Account {
				return "", nil
			}
		} else {
			arn := strings.SplitN(member, ":", 6)
			if len(arn) != 6 || arn[0] != "arn" || !accountPattern.MatchString(arn[4]) || arn[2] == "" || arn[5] == "" {
				return "", nil
			}
			if arn[1] != inventory.AWSPartition(s.Region) || resource && arn[4] != s.Account {
				return "", conflict
			}
			if !resource {
				kind, name, _ := strings.Cut(arn[5], "/")
				iam := arn[2] == "iam" && (kind == "role" || kind == "user")
				org := arn[2] == "organizations" && (kind == "organization" || kind == "ou")
				if name == "" || !iam && !org {
					return "", nil
				}
			}
		}
		return memberKey(share, member), nil
	case "aws_route53_record":
		name := strings.ToLower(strings.TrimSuffix(a.FQDN, "."))
		if name == "" || a.Zone == "" || a.Type == "" || !strings.EqualFold(strings.TrimSuffix(i.Attributes.Name, "."), name) {
			return "", nil // Relative names and escaped spellings are not guessed.
		}
		if conflicts(p.Zone, a.Zone) || conflicts(p.Type, a.Type) || conflicts(p.Set, a.Set) || conflicts(i.Identity.Name, a.FQDN) {
			return "", conflict
		}
		expected := a.Zone + "_" + strings.ToLower(i.Attributes.Name) + "_" + a.Type
		key := a.Zone + "/" + name + "/" + a.Type
		if a.Set != "" {
			expected += "_" + a.Set
			key = memberKey(key, a.Set)
		}
		// Terraformer seeds absolute DNS names and always includes the
		// set-identifier separator, even for simple routing.
		seeded := a.Zone + "_" + name + "._" + a.Type + "_" + a.Set
		if id != expected && id != seeded {
			return "", conflict
		}
		return key, nil
	}
	return "", nil
}

var generatedSuffix = lazyregexp.New(`^[0-9]{18}[0-9a-f]{8}$`)
var recordKey = lazyregexp.New(`^Z[A-Z0-9]+/[a-z0-9_-]+(?:\.[a-z0-9_-]+)*/[A-Z0-9]+(?:/[0-9a-f]{64})?$`)

func memberKey(parent, member string) string {
	return fmt.Sprintf("%s/%x", parent, sha256.Sum256([]byte(member)))
}

func (s scope) acceptPolicy(policy string, partition *string) bool {
	arn := strings.SplitN(policy, ":", 6)
	return len(arn) == 6 && arn[0] == "arn" && arn[2] == "iam" && arn[3] == "" && (arn[4] == "aws" || arn[4] == s.Account) && s.acceptPartition(arn[1], partition)
}

func canonicalDestination(key string) bool {
	_, cidr, _ := strings.Cut(key, "/")
	prefix, err := netip.ParsePrefix(cidr)
	return err == nil && prefix.Masked().String() == cidr
}
