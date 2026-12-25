// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/chenrui333/terraformer/internal/inventory"
)

type inventoryRead func(context.Context, aws.Config, string, *inventory.Collection) error

var inventoryReads = map[string]string{
	"aws_subnet": "ec2:DescribeSubnets", "aws_security_group": "ec2:DescribeSecurityGroups",
	"aws_iam_role": "iam:ListRoles", "aws_db_instance": "rds:DescribeDBInstances", "aws_rds_cluster": "rds:DescribeDBClusters",
}

var extendedReads = map[string]inventoryRead{}

// Keep SDK functions out of the offline inventory package. A collector
// supplies only allowlisted metadata for one requested type, never state.
func registerInventory(kind, permission string, read inventoryRead) {
	if read == nil || inventoryReads[kind] != "" || permission == "" {
		panic("invalid inventory reader: " + kind)
	}
	inventoryReads[kind] = permission
	extendedReads[kind] = read
}

// inventoryPages stops on a failed or repeated cursor. Even with no items,
// a continuation means the first page did not establish absence.
func inventoryPages(ctx context.Context, c *inventory.Collection, page func(*string) (*string, error)) error {
	var token *string
	seen := map[string]bool{}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		next, err := page(token)
		if err != nil {
			if token != nil {
				c.Status = inventory.Incomplete
			}
			return err
		}
		if next == nil || *next == "" {
			return nil
		}
		if seen[*next] || strings.TrimSpace(*next) == "" {
			c.Status = inventory.Incomplete
			return errors.New("repeated inventory page token")
		}
		seen[*next] = true
		token = next
	}
}

// InventoryTypes lists only sources actually linked into this binary.
func InventoryTypes() []string {
	kinds := make([]string, 0, len(inventoryReads))
	for k := range inventoryReads {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	return kinds
}
