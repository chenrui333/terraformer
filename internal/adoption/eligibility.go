// SPDX-License-Identifier: Apache-2.0

package adoption

import (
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
func verifiedTarget(typ string, r inventory.Resource) bool {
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
	}
	return true
}
