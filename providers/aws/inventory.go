// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/chenrui333/terraformer/internal/inventory"
)

var inventoryReads = map[string]string{
	"aws_vpc": "ec2:DescribeVpcs", "aws_subnet": "ec2:DescribeSubnets", "aws_security_group": "ec2:DescribeSecurityGroups",
	"aws_iam_role": "iam:ListRoles", "aws_db_instance": "rds:DescribeDBInstances", "aws_rds_cluster": "rds:DescribeDBClusters",
}

// Inventory uses only explicitly requested list operations, not Terraform
// refresh. The caller account is checked on both sides of the scan.
func Inventory(ctx context.Context, profile, region string, kinds []string) (inventory.Snapshot, error) {
	var empty inventory.Snapshot
	if len(kinds) == 0 || region == "" {
		return empty, errors.New("inventory requires types and an explicit region (global for IAM)")
	}
	seen := map[string]bool{}
	for _, k := range kinds {
		if inventoryReads[k] == "" || seen[k] || (k == "aws_iam_role") != (region == "global") {
			return empty, errors.New("unknown, duplicate or out-of-scope inventory type; scan IAM separately with --region global")
		}
		seen[k] = true
	}
	endpoint := region
	if region == "global" {
		endpoint = ""
	}
	options := []func(*config.LoadOptions) error{
		config.WithRegion(endpoint), config.WithDefaultRegion("us-east-1"),
		config.WithAssumeRoleCredentialOptions(func(o *stscreds.AssumeRoleOptions) {
			o.TokenProvider = func() (string, error) {
				fmt.Fprint(os.Stderr, "Assume Role MFA token code: ")
				var token string
				_, err := fmt.Fscan(os.Stdin, &token)
				return token, err
			}
		}),
	}
	if profile != "" {
		options = append(options, config.WithSharedConfigProfile(profile))
	}
	cfg, err := config.LoadDefaultConfig(ctx, options...)
	if err != nil {
		return empty, errors.New("cannot initialize AWS inventory")
	}
	return scanInventory(ctx, cfg, region, kinds)
}

func scanInventory(ctx context.Context, cfg aws.Config, region string, kinds []string) (inventory.Snapshot, error) {
	client := sts.NewFromConfig(cfg)
	account := func() string {
		out, err := client.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
		if err != nil {
			return ""
		}
		return aws.ToString(out.Account)
	}
	s := inventory.Snapshot{Version: inventory.Version, Provider: "aws", Region: region, Account: account()}
	if len(s.Account) != 12 || strings.Trim(s.Account, "0123456789") != "" {
		return inventory.Snapshot{}, errors.New("cannot verify AWS caller account")
	}
	for _, k := range kinds {
		c := inventory.Collection{Type: k, Status: inventory.Complete, Resources: []inventory.Resource{}}
		err := collectInventory(ctx, cfg, s.Account, &c)
		if ctx.Err() != nil {
			return inventory.Snapshot{}, ctx.Err()
		}
		if err != nil {
			c.Status = inventory.Incomplete
			if len(c.Resources) == 0 && !awsCredentialRefreshFailed(err) {
				switch {
				case awsDenied(err):
					c.Status = inventory.Denied
					c.Permission = inventoryReads[k]
				case awsUnsupported(err), awsOperationDisabled(err):
					c.Status = inventory.Unavailable
				}
			}
		}
		s.Collections = append(s.Collections, c)
	}
	if account() != s.Account {
		return inventory.Snapshot{}, errors.New("AWS caller changed or could not be verified")
	}
	return s, s.Normalize()
}

// Repeated cursors invalidate completeness even if a server returns an empty page.
func collectInventory(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	var token *string
	seen := map[string]bool{}
	add := func(id, name, owner string, external bool, config map[string]string, deps ...string) *inventory.Resource {
		if id == "" || owner == "" {
			c.Status = inventory.Incomplete
			return nil
		}
		item := inventory.Resource{ID: id, Name: name, Ownership: "account", Evidence: []string{"caller-account"}, Config: config}
		if owner != account {
			item.Ownership = "external"
			item.Evidence = []string{"foreign-account"}
		} else if external {
			item.Ownership = "external"
			item.Evidence = []string{"provider-managed"}
		}
		for _, dep := range deps {
			if dep != "" {
				item.Dependencies = append(item.Dependencies, dep)
			}
		}
		c.Resources = append(c.Resources, item)
		return &c.Resources[len(c.Resources)-1]
	}
	var ec *ec2SDKReader
	var db *rdsSDKReader
	var roles *iamSDKReader
	switch c.Type {
	case "aws_iam_role":
		roles = (*iamSDKReader)(iam.NewFromConfig(cfg))
	case "aws_db_instance", "aws_rds_cluster":
		db = (*rdsSDKReader)(rds.NewFromConfig(cfg))
	default:
		ec = (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	}
	for {
		switch c.Type {
		case "aws_vpc":
			p, err := ec.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{NextToken: token})
			if err != nil {
				return err
			}
			token = p.NextToken
			for _, v := range p.Vpcs {
				add(aws.ToString(v.VpcId), "", aws.ToString(v.OwnerId), aws.ToBool(v.IsDefault), map[string]string{"cidr": aws.ToString(v.CidrBlock), "tenancy": string(v.InstanceTenancy)})
			}
		case "aws_subnet":
			p, err := ec.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{NextToken: token})
			if err != nil {
				return err
			}
			token = p.NextToken
			for _, v := range p.Subnets {
				add(aws.ToString(v.SubnetId), "", aws.ToString(v.OwnerId), aws.ToBool(v.DefaultForAz), map[string]string{"cidr": aws.ToString(v.CidrBlock), "zone_id": aws.ToString(v.AvailabilityZoneId), "public_ip_on_launch": strconv.FormatBool(aws.ToBool(v.MapPublicIpOnLaunch))}, aws.ToString(v.VpcId))
			}
		case "aws_security_group":
			p, err := ec.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{NextToken: token})
			if err != nil {
				return err
			}
			token = p.NextToken
			for _, v := range p.SecurityGroups {
				add(aws.ToString(v.GroupId), aws.ToString(v.GroupName), aws.ToString(v.OwnerId), aws.ToString(v.GroupName) == "default", nil, aws.ToString(v.VpcId))
			}
		case "aws_iam_role":
			p, err := roles.ListRoles(ctx, &iam.ListRolesInput{Marker: token})
			if err != nil {
				return err
			}
			token = p.Marker
			if p.IsTruncated != (aws.ToString(token) != "") {
				return errors.New("inconsistent IAM pagination")
			}
			for _, v := range p.Roles {
				name := aws.ToString(v.RoleName)
				path := aws.ToString(v.Path)
				deps, err := trustedPrincipals(aws.ToString(v.AssumeRolePolicyDocument))
				if err != nil {
					c.Status = inventory.Incomplete
				}
				add(name, name, account, strings.HasPrefix(path, "/aws-service-role/") || strings.HasPrefix(path, "/aws-reserved/"), map[string]string{"path": path, "max_session_seconds": strconv.Itoa(int(aws.ToInt32(v.MaxSessionDuration)))}, deps...)
			}
		case "aws_db_instance":
			p, err := db.DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{Marker: token})
			if err != nil {
				return err
			}
			token = p.Marker
			for _, v := range p.DBInstances {
				engine := aws.ToString(v.Engine)
				cluster := aws.ToString(v.DBClusterIdentifier)
				config := map[string]string{"engine": engine, "engine_version": aws.ToString(v.EngineVersion), "instance_class": aws.ToString(v.DBInstanceClass), "multi_az": strconv.FormatBool(aws.ToBool(v.MultiAZ)), "encrypted": strconv.FormatBool(aws.ToBool(v.StorageEncrypted)), "storage_type": aws.ToString(v.StorageType)}
				if len(v.DBParameterGroups) == 1 {
					config["parameter_group"] = aws.ToString(v.DBParameterGroups[0].DBParameterGroupName)
				}
				if len(v.OptionGroupMemberships) == 1 {
					config["option_group"] = aws.ToString(v.OptionGroupMemberships[0].OptionGroupName)
				}
				item := add(aws.ToString(v.DbiResourceId), aws.ToString(v.DBInstanceIdentifier), account, cluster != "" || rdsForeignEngine(v.Engine), config, cluster)
				checkInventoryDB(item, v.DBInstanceStatus)
			}
		case "aws_rds_cluster":
			p, err := db.DescribeDBClusters(ctx, &rds.DescribeDBClustersInput{Marker: token})
			if err != nil {
				return err
			}
			token = p.Marker
			for _, v := range p.DBClusters {
				name := aws.ToString(v.DBClusterIdentifier)
				engine := aws.ToString(v.Engine)
				item := add(name, name, account, rdsForeignEngine(v.Engine), map[string]string{"engine": engine, "engine_version": aws.ToString(v.EngineVersion), "parameter_group": aws.ToString(v.DBClusterParameterGroup), "encrypted": strconv.FormatBool(aws.ToBool(v.StorageEncrypted)), "port": strconv.Itoa(int(aws.ToInt32(v.Port)))})
				checkInventoryDB(item, v.Status)
			}
		}
		next := aws.ToString(token)
		if next == "" {
			return nil
		}
		if seen[next] {
			return errors.New("repeated page token")
		}
		seen[next] = true
	}
}

func checkInventoryDB(item *inventory.Resource, status *string) {
	if item != nil && item.Ownership == "account" && !rdsStatusImportable(aws.ToString(status)) {
		item.Ownership = "unknown"
		item.Evidence = []string{"database-not-ready"}
	}
}

// Keep principal edges only; never copy inline policies or conditions.
func trustedPrincipals(raw string) ([]string, error) {
	data, err := url.PathUnescape(raw)
	if err != nil {
		return nil, err
	}
	var doc struct{ Statement json.RawMessage }
	if json.Unmarshal([]byte(data), &doc) != nil || len(doc.Statement) == 0 {
		return nil, errors.New("invalid trust policy")
	}
	if doc.Statement[0] == '{' {
		doc.Statement = append(append([]byte{'['}, doc.Statement...), ']')
	}
	var statements []struct {
		Effect    string
		Principal json.RawMessage
	}
	if json.Unmarshal(doc.Statement, &statements) != nil || len(statements) == 0 {
		return nil, errors.New("invalid trust statements")
	}
	var ids []string
	for _, s := range statements {
		if s.Effect != "Allow" {
			continue
		}
		var principal map[string]json.RawMessage
		if string(s.Principal) == `"*"` {
			ids = append(ids, "*")
			continue
		}
		if json.Unmarshal(s.Principal, &principal) != nil || principal == nil {
			return nil, errors.New("unsupported trust principal")
		}
		for _, k := range []string{"AWS", "Federated", "Service"} {
			if value, ok := principal[k]; ok {
				var one string
				var many []string
				switch {
				case json.Unmarshal(value, &one) == nil && one != "":
					ids = append(ids, one)
				case json.Unmarshal(value, &many) == nil && len(many) > 0:
					ids = append(ids, many...)
				default:
					return nil, errors.New("invalid principal")
				}
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}
