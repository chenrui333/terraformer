// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func identityID(kind, id string) bool {
	spec, _ := inventory.Lookup(kind)
	return spec.StateID.MatchString(id)
}

func validIAMPath(path string) bool {
	return strings.HasPrefix(path, "/") && strings.HasSuffix(path, "/")
}

func identityRoleName(ref arn.ARN, partition string) string {
	if ref.Partition != partition || ref.Service != "iam" || ref.Region != "" || !accountNumber.MatchString(ref.AccountID) || !strings.HasPrefix(ref.Resource, "role/") {
		return ""
	}
	name := ref.Resource[strings.LastIndexByte(ref.Resource, '/')+1:]
	if !identityID("aws_iam_role", name) {
		return ""
	}
	return name
}

// Keep the full principal strings for v1 comparisons, including paths. Only
// exact IAM ARNs also identify a typed resource, never account roots or '*'.
func inventoryRoleTrust(raw, partition string) ([]string, []inventory.Link, error) {
	ids, err := trustedPrincipals(raw)
	if err != nil {
		return nil, nil, err
	}
	var links []inventory.Link
	for _, id := range ids {
		ref, err := arn.Parse(id)
		if err != nil || ref.Partition != partition {
			continue
		}
		link := inventory.Link{Relation: "trust_principal", Account: ref.AccountID, Region: "global"}
		if name := identityRoleName(ref, partition); name != "" {
			link.Type, link.ID = "aws_iam_role", name
		} else if identityID("aws_iam_openid_connect_provider", id) {
			link.Type, link.ID = "aws_iam_openid_connect_provider", id
		} else {
			continue
		}
		links = append(links, link)
	}
	return ids, links, nil
}
