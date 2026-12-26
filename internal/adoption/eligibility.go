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
		"aws_internet_gateway", "aws_secretsmanager_secret", "aws_efs_file_system":
		return spec.ImportByID, true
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
		return callerProven(r) && !strings.HasPrefix(path, "/service-role/") &&
			!strings.HasPrefix(path, "/aws-service-role/") && !strings.HasPrefix(path, "/aws-reserved/")
	case "aws_route53_zone":
		return callerProven(r) && r.Name != "" && r.Config["private"] == "false"
	case "aws_efs_file_system":
		return callerVetted(r)
	case "aws_secretsmanager_secret":
		// The service reserves "!" for secrets that another service manages.
		// AWS appends a hyphen and six characters to the name in the ARN.
		return callerVetted(r) && r.Name != "" && !strings.Contains(r.Name, "!") && len(r.ID) > 7 && strings.HasSuffix(r.ID[:len(r.ID)-7], ":secret:"+r.Name) &&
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
		return callerVetted(r) && vpc != "" && accountOwned(s, "aws_vpc", vpc)
	}
	return true
}

func callerProven(r inventory.Resource) bool { return slices.Contains(r.Evidence, "caller-account") }

// callerVetted requires both ownership and tag evidence. Discovery records a
// controller named by a tag as an external owner.
func callerVetted(r inventory.Resource) bool {
	return callerProven(r) && slices.Contains(r.Evidence, inventory.TagsInspected)
}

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
