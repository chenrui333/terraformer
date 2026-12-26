// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"slices"
	"strconv"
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

func dataBool(fields map[string]string, name string, v *bool) {
	if v != nil {
		fields[name] = strconv.FormatBool(*v)
	}
}

// The none argument follows inventory.SetOptional.
func dataInt[T int32 | int64](fields map[string]string, name string, v *T, none bool) {
	var value string
	if v != nil {
		value = strconv.FormatInt(int64(*v), 10)
	}
	inventory.SetOptional(fields, name, value, none)
}

func dataFloat(fields map[string]string, name string, v *float64, none bool) {
	var value string
	if v != nil {
		value = strconv.FormatFloat(*v, 'f', -1, 64)
	}
	inventory.SetOptional(fields, name, value, none)
}

// dataSet returns distinct values in a stable order. A blank value or one
// containing the separator has no unambiguous form, so the set stays unknown.
func dataSet[S ~string](values []S) string {
	set := make([]string, len(values))
	for i, v := range values {
		if v == "" || strings.Contains(string(v), ",") {
			return ""
		}
		set[i] = string(v)
	}
	slices.Sort(set)
	return strings.Join(slices.Compact(set), ",")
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
