// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// ProposalEligibility reports type-level support, not object ownership or
// destination safety. A catalog import ID alone cannot authorize proposals.
func ProposalEligibility(typ string) (canImport, canMove bool) {
	spec, ok := inventory.Lookup(typ)
	if !ok || spec.StateID == nil {
		return false, false
	}
	switch typ {
	case "aws_eks_pod_identity_association", "aws_kms_alias", "aws_iam_policy", "aws_route53_zone":
		return spec.ImportByID, true
	}
	eligible := originalType(typ) || vettedType(typ)
	return eligible && spec.ImportByID, eligible
}

// vettedTypes lists the types whose proposals require that a scan with
// --inspect-managers looked for other managers. The other types had proposals
// before tags were recorded, or their list responses have no tags. No tag
// proves nothing by itself: older stacks left it out, so the stacks count too,
// and tag_evidence.json shows that today's managers tag the type.
var vettedTypes = []string{
	"aws_internet_gateway", "aws_secretsmanager_secret", "aws_efs_file_system",
	"aws_vpc_endpoint", "aws_vpc_endpoint_service", "aws_network_acl", "aws_route_table", "aws_vpc_dhcp_options", "aws_vpc_peering_connection",
	"aws_nat_gateway", "aws_egress_only_internet_gateway", "aws_flow_log", "aws_ec2_managed_prefix_list",
	"aws_ec2_transit_gateway", "aws_ec2_transit_gateway_route_table", "aws_ec2_transit_gateway_vpc_attachment", "aws_ec2_transit_gateway_peering_attachment",
	"aws_networkfirewall_firewall", "aws_networkfirewall_firewall_policy",
	"aws_lb", "aws_autoscaling_group", "aws_rds_cluster_instance", "aws_efs_access_point",
	"aws_eks_cluster", "aws_eks_node_group", "aws_eks_fargate_profile",
	"aws_api_gateway_rest_api", "aws_apigatewayv2_api",
	"aws_s3_bucket", "aws_ecs_cluster", "aws_ecs_capacity_provider", "aws_backup_vault", "aws_backup_plan",
	"aws_db_parameter_group", "aws_rds_cluster_parameter_group",
	"aws_cloudwatch_event_bus", "aws_cloudwatch_event_rule", "aws_scheduler_schedule_group",
	"aws_docdb_cluster", "aws_docdb_cluster_instance", "aws_neptune_cluster", "aws_neptune_cluster_instance", "aws_redshift_cluster",
	"aws_db_proxy", "aws_db_proxy_endpoint", "aws_dms_replication_subnet_group", "aws_sfn_state_machine",
	"aws_eks_addon", "aws_eks_identity_provider_config", "aws_lambda_event_source_mapping",
	"aws_route53_resolver_firewall_domain_list", "aws_route53_resolver_firewall_rule_group", "aws_route53_resolver_query_log_config",
}

// untaggedTypes lists the import proposals whose object a common controller can
// manage without a tag or stack. untagged_managers.json names the controllers.
var untaggedTypes = []string{
	"aws_api_gateway_rest_api", "aws_apigatewayv2_api", "aws_db_parameter_group", "aws_ec2_transit_gateway", "aws_ec2_transit_gateway_route_table",
	"aws_ec2_transit_gateway_vpc_attachment", "aws_ecs_cluster", "aws_efs_access_point", "aws_efs_file_system",
	"aws_eks_node_group", "aws_eks_pod_identity_association", "aws_flow_log", "aws_iam_policy", "aws_iam_role", "aws_internet_gateway",
	"aws_lb", "aws_nat_gateway", "aws_rds_cluster_instance", "aws_rds_cluster_parameter_group", "aws_route53_zone", "aws_route_table", "aws_s3_bucket",
	"aws_secretsmanager_secret", "aws_security_group", "aws_sfn_state_machine", "aws_subnet", "aws_vpc", "aws_vpc_endpoint", "aws_vpc_endpoint_service",
	"aws_vpc_peering_connection",
}

func untaggedType(typ string) bool { return slices.Contains(untaggedTypes, typ) }

func vettedType(typ string) bool { return slices.Contains(vettedTypes, typ) }

// reviewable reports whether the snapshot can support a proposal at all.
func reviewable(typ string, r inventory.Resource) bool {
	return !vettedType(typ) || managersInspected(r)
}

func managersInspected(r inventory.Resource) bool {
	return slices.Contains(r.Evidence, inventory.TagsInspected) && slices.Contains(r.Evidence, inventory.StacksInspected)
}

// importID returns the key that the importer accepts, which is not always the
// key of the observation.
func importID(typ, id string) string {
	if typ == "aws_ecs_cluster" {
		return id[strings.LastIndexByte(id, '/')+1:]
	}
	return id
}

// parentType names the parent whose owner alone can create objects of a type
// that EC2 describes without an owner. VPC sharing gives participants no way
// to create NAT or egress-only internet gateways. They can create flow logs
// only for their own network interfaces, not for the VPC. Only the owner of a
// transit gateway can create its route tables.
func parentType(typ string) string {
	switch typ {
	case "aws_nat_gateway", "aws_egress_only_internet_gateway", "aws_flow_log":
		return "aws_vpc"
	case "aws_ec2_transit_gateway_route_table":
		return "aws_ec2_transit_gateway"
	}
	return ""
}

// proveOwner replaces a missing owner by that of the one parent, if the same
// inventory shows it as account-owned in a complete collection.
func proveOwner(typ string, r inventory.Resource, s *inventory.Snapshot) inventory.Resource {
	parent := parentType(typ)
	if parent == "" || r.Ownership != "unknown" || !slices.Contains(r.Evidence, inventory.OwnerUnverified) || !reviewable(typ, r) || slices.ContainsFunc(r.Evidence, func(code string) bool {
		return code != inventory.OwnerUnverified && code != inventory.TagsInspected && code != inventory.StacksInspected
	}) {
		return r
	}
	if id := onlyLink(r, parent, s); id == "" || !accountOwned(s, parent, id) {
		return r
	}
	r.Ownership = "account"
	r.Evidence = slices.Clone(r.Evidence)
	r.Evidence[slices.Index(r.Evidence, inventory.OwnerUnverified)] = "caller-account"
	return r
}

// onlyLink returns the target if all links of a type name one object in scope.
func onlyLink(r inventory.Resource, typ string, s *inventory.Snapshot) (id string) {
	for _, l := range r.Links {
		if l.Type != typ {
			continue
		}
		if id != "" && l.ID != id || conflicts(l.Account, s.Account) || conflicts(l.Region, s.Region) {
			return ""
		}
		id = l.ID
	}
	return id
}

func policyPathName(arn string) (string, string) {
	_, resource, ok := strings.Cut(arn, ":policy")
	if !ok {
		return "", ""
	}
	end := strings.LastIndexByte(resource, '/') + 1
	return resource[:end], resource[end:]
}

// These checks restrict proposals, not exact state matching. In particular
// private zones and partial older snapshots can still have known owners.
func verifiedTarget(typ string, r inventory.Resource, s *inventory.Snapshot) bool {
	if vettedType(typ) && !callerVetted(r) {
		return false
	}
	switch typ {
	case "aws_iam_policy":
		path, name := policyPathName(r.ID)
		if name == "" || len(name) > 128 || name != r.Name || path != r.Config["path"] || len(path) > 512 {
			return false
		}
		path = strings.ToLower(path)
		return callerProven(r) && !strings.HasPrefix(path, "/service-role/") &&
			!strings.HasPrefix(path, "/aws-service-role/") && !strings.HasPrefix(path, "/aws-reserved/")
	case "aws_route53_zone":
		return callerProven(r) && r.Name != "" && r.Config["private"] == "false"
	case "aws_secretsmanager_secret":
		// The service reserves "!" for secrets that another service manages.
		// AWS appends a hyphen and six characters to the name in the ARN.
		return r.Name != "" && !strings.Contains(r.Name, "!") && len(r.ID) > 7 && strings.HasSuffix(r.ID[:len(r.ID)-7], ":secret:"+r.Name) &&
			!slices.ContainsFunc(r.Links, func(l inventory.Link) bool { return l.Relation == "primary_secret" })
	case "aws_internet_gateway":
		// EC2 does not label the default VPC's gateway. Require proof that
		// the attached VPC is neither default nor foreign.
		vpc := onlyLink(r, "aws_vpc", s)
		return vpc != "" && !slices.ContainsFunc(r.Links, func(l inventory.Link) bool { return l.Type == "aws_vpc" && l.Inferred }) &&
			accountOwned(s, "aws_vpc", vpc)
	case "aws_vpc_endpoint":
		// GuardDuty can create endpoints for its own service in the account.
		// Other AWS services create endpoints for private services, which
		// have no recorded name.
		service := r.Config["service"]
		return (strings.HasPrefix(service, "com.amazonaws.") || strings.HasPrefix(service, "cn.com.amazonaws.") || strings.HasPrefix(service, "aws.")) &&
			!strings.Contains(service, "guardduty")
	case "aws_nat_gateway":
		// EC2 also lists gateways that failed or were deleted in the last hour.
		// The provider plans a change right after it imports a regional gateway.
		return r.Config["state"] == "available" && r.Config["availability_mode"] == "zonal"
	case "aws_flow_log":
		return r.Config["status"] == "ACTIVE"
	case "aws_ec2_transit_gateway_route_table":
		// The gateway creates and deletes its default route table.
		return r.Config["state"] == "available" && r.Config["default_association"] == "false" && r.Config["default_propagation"] == "false"
	case "aws_autoscaling_group":
		// Names can contain template sequences, which HCL would evaluate.
		return !strings.Contains(r.ID, "${") && !strings.Contains(r.ID, "%{")
	case "aws_s3_bucket":
		// Elastic Beanstalk creates and uses one bucket per region.
		return !strings.HasPrefix(r.ID, "elasticbeanstalk-")
	case "aws_ecs_cluster":
		// AWS Batch runs a cluster for each compute environment, and ECS
		// creates the default one by itself.
		return !strings.HasSuffix(r.ID, ":cluster/default") && !strings.HasPrefix(r.Name, "AWSBatch") && !strings.Contains(r.Name, "_Batch_")
	case "aws_backup_plan":
		// EFS keeps its automatic plan below aws/.
		return !strings.Contains(r.ID, "/")
	case "aws_cloudwatch_event_bus":
		return !strings.HasPrefix(r.ID, "aws.partner/")
	case "aws_eks_addon":
		// GuardDuty installs and updates its agent by itself.
		return !strings.HasSuffix(r.ID, ":aws-guardduty-agent")
	case "aws_dms_replication_subnet_group":
		// DMS creates this group for a replication instance without one.
		return r.ID != "default" && !strings.HasPrefix(r.ID, "default-")
	}
	return true
}

func callerProven(r inventory.Resource) bool { return slices.Contains(r.Evidence, "caller-account") }

// callerVetted requires that the caller owns the object and that no tag or
// stack names another manager.
func callerVetted(r inventory.Resource) bool { return callerProven(r) && managersInspected(r) }

func accountOwned(s *inventory.Snapshot, typ, id string) bool {
	for _, col := range s.Collections {
		if col.Type != typ {
			continue
		}
		return col.Status == inventory.Complete && slices.ContainsFunc(col.Resources, func(r inventory.Resource) bool {
			return r.ID == id && callerProven(r) && ownership(typ, r) == "account"
		})
	}
	return false
}
