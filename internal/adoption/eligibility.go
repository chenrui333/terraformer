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
	case "aws_eks_pod_identity_association", "aws_kms_alias", "aws_iam_policy", "aws_route53_zone",
		"aws_db_parameter_group", "aws_rds_cluster_parameter_group", "aws_internet_gateway",
		"aws_kms_key", "aws_secretsmanager_secret":
		return spec.ImportByID, true
	case "aws_db_subnet_group":
		// RDS, DocumentDB and Neptune resources can all import the same name.
		// Only an existing state owner proves the intended type.
		return false, true
	default:
		original := originalType(typ)
		return original && spec.ImportByID, original
	}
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
	switch typ {
	case "aws_iam_policy":
		path, name := policyPathName(r.ID)
		if name == "" || len(name) > 128 || name != r.Name || path != r.Config["path"] || len(path) > 512 {
			return false
		}
		path = strings.ToLower(path)
		return len(r.Evidence) > 0 && !strings.HasPrefix(path, "/service-role/") &&
			!strings.HasPrefix(path, "/aws-service-role/") && !strings.HasPrefix(path, "/aws-reserved/")
	case "aws_route53_zone":
		return len(r.Evidence) > 0 && r.Name != "" && r.Config["private"] == "false"
	case "aws_db_parameter_group", "aws_rds_cluster_parameter_group":
		family := strings.ToLower(r.Config["family"])
		return len(r.Evidence) > 0 && r.Name == r.ID && r.Config["default_group"] == "false" && !strings.HasPrefix(r.ID, "default") &&
			family != "" && !strings.HasPrefix(family, "docdb") && !strings.HasPrefix(family, "neptune")
	case "aws_db_subnet_group":
		// The RDS console names the groups it sets up for EC2 with the second prefix.
		return len(r.Evidence) > 0 && r.Name == r.ID && !strings.HasPrefix(strings.ToLower(r.ID), "default") && !strings.HasPrefix(r.ID, "rds-ec2-")
	case "aws_kms_key":
		// External material and replicas belong to other resource types.
		state, multiRegion := r.Config["key_state"], r.Config["multi_region_key_type"]
		return len(r.Evidence) > 0 && r.Config["key_manager"] == "CUSTOMER" && r.Config["origin"] == "AWS_KMS" &&
			(state == "Enabled" || state == "Disabled") && multiRegion != "REPLICA" && (multiRegion == "PRIMARY" || !strings.HasPrefix(r.ID, "mrk-"))
	case "aws_secretsmanager_secret":
		// The service reserves "!" for secrets that another service manages.
		// AWS appends a hyphen and six characters to the name in the ARN.
		return len(r.Evidence) > 0 && r.Name != "" && !strings.Contains(r.Name, "!") && len(r.ID) > 7 && strings.HasSuffix(r.ID[:len(r.ID)-7], ":secret:"+r.Name) &&
			!slices.ContainsFunc(r.Links, func(l inventory.Link) bool { return l.Relation == "primary_secret" })
	case "aws_internet_gateway":
		// EC2 does not label the default VPC's gateway. Require proof that
		// the attached VPC is neither default nor foreign.
		var vpc string
		for _, l := range r.Links {
			if l.Type != "aws_vpc" {
				continue
			}
			if vpc != "" || l.Inferred || conflicts(l.Account, s.Account) || conflicts(l.Region, s.Region) {
				return false
			}
			vpc = l.ID
		}
		return len(r.Evidence) > 0 && vpc != "" && accountOwned(s, "aws_vpc", vpc)
	}
	return true
}

func accountOwned(s *inventory.Snapshot, typ, id string) bool {
	for _, col := range s.Collections {
		if col.Type != typ {
			continue
		}
		return col.Status == inventory.Complete && slices.ContainsFunc(col.Resources, func(r inventory.Resource) bool {
			return r.ID == id && len(r.Evidence) > 0 && ownership(typ, r) == "account"
		})
	}
	return false
}
