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
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/version"
	strict "sigs.k8s.io/json"
)

// Inventory uses only explicitly requested list operations, not Terraform
// refresh. The caller account is checked on both sides of the scan.
func Inventory(ctx context.Context, profile, region string, kinds []string) (inventory.Snapshot, error) {
	return inventoryWithVersion(ctx, profile, region, kinds, inventory.Version, nil)
}

// InventoryV2 records provenance from the same verified session as the reads.
func InventoryV2(ctx context.Context, profile, region string, kinds []string) (inventory.Snapshot, error) {
	return inventoryWithVersion(ctx, profile, region, kinds, inventory.Version2, nil)
}

func inventoryWithVersion(ctx context.Context, profile, region string, kinds []string, schema int, enrich inventoryRead) (inventory.Snapshot, error) {
	var empty inventory.Snapshot
	if len(kinds) == 0 || region != "global" && inventory.AWSPartition(region) == "" {
		return empty, errors.New("inventory requires types and an explicit region; use global for global services")
	}
	seen := map[string]bool{}
	for _, k := range kinds {
		spec, ok := inventory.Lookup(k)
		if !ok || inventoryReads[k] == "" || seen[k] || spec.Global != (region == "global") {
			return empty, errors.New("unknown, duplicate or out-of-scope inventory type; check --help and scan global services separately with --region global")
		}
		seen[k] = true
	}
	if err := checkAWSEndpoints(); err != nil {
		return empty, err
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
	return scanInventoryVersion(ctx, cfg, region, kinds, schema, enrich)
}

func scanInventory(ctx context.Context, cfg aws.Config, region string, kinds []string) (inventory.Snapshot, error) {
	return scanInventoryVersion(ctx, cfg, region, kinds, inventory.Version, nil)
}

func scanInventoryVersion(ctx context.Context, cfg aws.Config, region string, kinds []string, schema int, enrich inventoryRead) (inventory.Snapshot, error) {
	partition := inventory.AWSPartition(cfg.Region)
	if partition == "" || region != "global" && cfg.Region != region {
		return inventory.Snapshot{}, errors.New("AWS endpoint region does not match inventory scope")
	}
	var p AWSProvider
	if err := p.verifySession(ctx, cfg); err != nil {
		return inventory.Snapshot{}, err
	}
	caller := p.session.caller
	if caller.partition != partition {
		return inventory.Snapshot{}, errors.New("AWS caller partition does not match endpoint region")
	}
	s := inventory.Snapshot{Version: schema, Provider: "aws", Region: region, Account: caller.account}
	if schema == inventory.Version2 {
		s.Provenance = &inventory.Provenance{
			Partition: caller.partition, EndpointRegion: cfg.Region,
			StartedAt: time.Now().UTC(), TerraformerVersion: version.Version,
			SelectedTypes: slices.Clone(kinds), ReadPermissions: make(map[string]string, len(kinds)),
		}
		if version.GitCommit != "unknown" {
			s.Provenance.SourceCommit = version.GitCommit
		}
	}
	for _, k := range kinds {
		if s.Provenance != nil {
			s.Provenance.ReadPermissions[k] = inventoryReads[k]
		}
		c := inventory.Collection{Type: k, Status: inventory.Complete, Resources: []inventory.Resource{}}
		if err := finishRead(ctx, &c, collectInventory(ctx, p.session.cfg, caller, &c)); err != nil {
			return inventory.Snapshot{}, err
		}
		s.Collections = append(s.Collections, c)
	}
	// Only after all lists: a stack that was read before an object was listed
	// does not show who created that object.
	for i := range s.Collections {
		c := &s.Collections[i]
		if enrich == nil || c.Status != inventory.Complete || len(c.Resources) == 0 {
			continue
		}
		if err := finishRead(ctx, c, enrich(ctx, p.session.cfg, caller.account, c)); err != nil {
			return inventory.Snapshot{}, err
		}
	}
	got, err := p.session.identity(ctx)
	if err != nil {
		return inventory.Snapshot{}, err
	}
	if got != caller {
		return inventory.Snapshot{}, errors.New("AWS caller changed during inventory")
	}
	if s.Provenance != nil {
		s.Provenance.CompletedAt = time.Now().UTC()
	}
	if err := s.Normalize(); err != nil {
		return inventory.Snapshot{}, err
	}
	return s, nil
}

// finishRead records a failed read in the status of its collection. Only an
// interruption stops the scan.
//
//listcheck:allow error the collection records the failure in its status
func finishRead(ctx context.Context, c *inventory.Collection, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Only first-request failures describe the whole collection.
	if err != nil && c.Status == inventory.Complete {
		switch {
		case len(c.Resources) != 0 || awsCredentialRefreshFailed(err):
			c.Status = inventory.Incomplete
		case awsUnsupported(err), awsOperationDisabled(err):
			c.Status = inventory.Unavailable
		case awsDenied(err):
			c.Status = inventory.Denied
			c.Permission = inventoryReads[c.Type]
		default:
			c.Status = inventory.Incomplete
		}
	}
	return nil
}

// Repeated cursors invalidate completeness even if a server returns an empty page.
func collectInventory(ctx context.Context, cfg aws.Config, caller verifiedCaller, c *inventory.Collection) error {
	account := caller.account
	if read := extendedReads[c.Type]; read != nil {
		return read(ctx, cfg, account, c)
	}
	var token *string
	// An empty first page still establishes that the operation succeeded.
	pageError := func(err error) error {
		if token != nil {
			c.Status = inventory.Incomplete
		}
		return err
	}
	seen := map[string]bool{}
	networkOwnership := func(item *inventory.Resource, known bool) {
		if item != nil && item.Ownership == "account" && !known {
			item.Ownership = "unknown"
			item.Evidence = []string{"default-status-unknown"}
		}
	}
	var arnPrefix string
	var ec *ec2SDKReader
	var db *rdsSDKReader
	var roles *iamSDKReader
	var roleNames map[string]bool
	switch c.Type {
	case "aws_iam_role":
		roles = (*iamSDKReader)(iam.NewFromConfig(cfg))
		roleNames = make(map[string]bool)
		arnPrefix = "arn:" + caller.partition + ":iam::" + account + ":role"
	case "aws_db_instance", "aws_rds_cluster":
		db = (*rdsSDKReader)(rds.NewFromConfig(cfg))
		arnPrefix = "arn:" + caller.partition + ":rds:" + cfg.Region + ":" + account + ":"
	default:
		ec = (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch c.Type {
		case "aws_subnet":
			p, err := ec.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{NextToken: token})
			if err != nil {
				return pageError(err)
			}
			if p.Subnets == nil {
				return errors.New("missing subnet list")
			}
			token = p.NextToken
			for _, v := range p.Subnets {
				config := map[string]string{"cidr": aws.ToString(v.CidrBlock), "zone_id": aws.ToString(v.AvailabilityZoneId)}
				dataBool(config, "public_ip_on_launch", v.MapPublicIpOnLaunch)
				dataBool(config, "assign_ipv6_address_on_creation", v.AssignIpv6AddressOnCreation)
				dataBool(config, "enable_dns64", v.EnableDns64)
				dataBool(config, "ipv6_native", v.Ipv6Native)
				item := addObservation(c, account, aws.ToString(v.SubnetId), "", aws.ToString(v.OwnerId), aws.ToBool(v.DefaultForAz), config, aws.ToString(v.VpcId))
				item.VetControllers(ec2TagMap(v.Tags))
				networkOwnership(item, v.DefaultForAz != nil)
			}
		case "aws_security_group":
			p, err := ec.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{NextToken: token})
			if err != nil {
				return pageError(err)
			}
			if p.SecurityGroups == nil {
				return errors.New("missing security group list")
			}
			token = p.NextToken
			for _, v := range p.SecurityGroups {
				name := aws.ToString(v.GroupName)
				item := addObservation(c, account, aws.ToString(v.GroupId), name, aws.ToString(v.OwnerId), name == "default", securityGroupFields(&v), aws.ToString(v.VpcId))
				item.VetControllers(ec2TagMap(v.Tags))
				networkOwnership(item, name != "")
			}
		case "aws_iam_role":
			p, err := roles.ListRoles(ctx, &iam.ListRolesInput{Marker: token})
			if err != nil {
				return pageError(err)
			}
			token = p.Marker
			if p.Roles == nil || p.IsTruncated != (aws.ToString(token) != "") {
				return errors.New("inconsistent IAM pagination")
			}
			for _, v := range p.Roles {
				name := aws.ToString(v.RoleName)
				path := aws.ToString(v.Path)
				if !validIAMPath(path) || !identityID(c.Type, name) || aws.ToString(v.Arn) != arnPrefix+path+name || roleNames[name] {
					c.Status = inventory.Incomplete
					continue
				}
				roleNames[name] = true
				deps, links, err := inventoryRoleTrust(aws.ToString(v.AssumeRolePolicyDocument), caller.partition)
				if err != nil {
					c.Status = inventory.Incomplete
				}
				config := map[string]string{"path": path}
				dataInt(config, "max_session_seconds", v.MaxSessionDuration, false)
				item := addObservation(c, account, name, name, account, strings.HasPrefix(path, "/aws-service-role/") || strings.HasPrefix(path, "/aws-reserved/"), config, deps...)
				item.Links = links
			}
		case "aws_db_instance":
			p, err := db.DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{Marker: token})
			if err != nil {
				return pageError(err)
			}
			if p.DBInstances == nil {
				return errors.New("missing DB instance list")
			}
			token = p.Marker
			for _, v := range p.DBInstances {
				name := aws.ToString(v.DBInstanceIdentifier)
				if name == "" || aws.ToString(v.DBInstanceArn) != arnPrefix+"db:"+name {
					c.Status = inventory.Incomplete
					continue
				}
				engine := aws.ToString(v.Engine)
				cluster := aws.ToString(v.DBClusterIdentifier)
				config := map[string]string{"engine": engine, "engine_version": aws.ToString(v.EngineVersion), "instance_class": aws.ToString(v.DBInstanceClass), "storage_type": aws.ToString(v.StorageType)}
				dataBool(config, "multi_az", v.MultiAZ)
				dataBool(config, "encrypted", v.StorageEncrypted)
				if len(v.DBParameterGroups) == 1 {
					config["parameter_group"] = aws.ToString(v.DBParameterGroups[0].DBParameterGroupName)
				}
				if len(v.OptionGroupMemberships) == 1 {
					config["option_group"] = aws.ToString(v.OptionGroupMemberships[0].OptionGroupName)
				}
				dataInstanceFields(config, &v)
				item := addObservation(c, account, aws.ToString(v.DbiResourceId), name, account, cluster != "" || rdsForeignEngine(v.Engine), config, cluster)
				item.VetControllers(rdsTagMap(v.TagList))
				checkInventoryDB(item, v.DBInstanceStatus)
				dataInstanceLinks(item, &v)
			}
		case "aws_rds_cluster":
			p, err := db.DescribeDBClusters(ctx, &rds.DescribeDBClustersInput{Marker: token})
			if err != nil {
				return pageError(err)
			}
			if p.DBClusters == nil {
				return errors.New("missing DB cluster list")
			}
			token = p.Marker
			for _, v := range p.DBClusters {
				name := aws.ToString(v.DBClusterIdentifier)
				if aws.ToString(v.DBClusterArn) != arnPrefix+"cluster:"+name {
					c.Status = inventory.Incomplete
					continue
				}
				engine := aws.ToString(v.Engine)
				config := map[string]string{"engine": engine, "engine_version": aws.ToString(v.EngineVersion), "parameter_group": aws.ToString(v.DBClusterParameterGroup)}
				dataBool(config, "encrypted", v.StorageEncrypted)
				dataInt(config, "port", v.Port, false)
				dataClusterFields(config, &v)
				item := addObservation(c, account, name, name, account, rdsForeignEngine(v.Engine), config)
				item.VetControllers(rdsTagMap(v.TagList))
				checkInventoryDB(item, v.Status)
				if item != nil {
					dataClusterLinks(item, &v)
					if id := aws.ToString(v.DBSubnetGroup); id != "" {
						item.Links = append(item.Links, inventory.Link{Type: "aws_db_subnet_group", Relation: "uses", ID: id})
					}
					if id := aws.ToString(v.DBClusterParameterGroup); id != "" {
						item.Links = append(item.Links, inventory.Link{Type: "aws_rds_cluster_parameter_group", Relation: "uses", ID: id})
					}
					for _, group := range v.VpcSecurityGroups {
						if id := aws.ToString(group.VpcSecurityGroupId); id != "" {
							item.Links = append(item.Links, inventory.Link{Type: "aws_security_group", Relation: "uses", ID: id, Inferred: true})
						}
					}
				}
			}
		}
		next := aws.ToString(token)
		if next == "" {
			return nil
		}
		if seen[next] || strings.TrimSpace(next) == "" {
			return errors.New("invalid page token")
		}
		seen[next] = true
	}
}

// tagMap preserves nil: an omitted list does not prove a lack of tags.
func tagMap[T any](list []T, pair func(*T) (key, value *string)) map[string]string {
	if list == nil {
		return nil
	}
	tags := make(map[string]string, len(list))
	for i := range list {
		key, value := pair(&list[i])
		addTag(tags, aws.ToString(key), aws.ToString(value))
	}
	return tags
}

// addTag marks a repeated key with an empty one. AWS allows neither, and an
// empty key shows that the tags cannot rule out a manager.
func addTag(tags map[string]string, key, value string) {
	if _, repeated := tags[key]; repeated {
		key, value = "", ""
	}
	tags[key] = value
}

func ec2TagMap(list []ec2types.Tag) map[string]string {
	return tagMap(list, func(t *ec2types.Tag) (*string, *string) { return t.Key, t.Value })
}

func rdsTagMap(list []rdstypes.Tag) map[string]string {
	return tagMap(list, func(t *rdstypes.Tag) (*string, *string) { return t.Key, t.Value })
}

func checkInventoryDB(item *inventory.Resource, status *string) {
	if item != nil && item.Ownership == "account" && !rdsStatusImportable(aws.ToString(status)) {
		item.Ownership = "unknown"
		item.Evidence = []string{"database-not-ready"}
	}
}

// Keep principal edges only; never copy inline policies or conditions.
func trustedPrincipals(raw string) ([]string, error) {
	data := strings.TrimSpace(raw)
	if !strings.HasPrefix(data, "{") {
		var err error
		data, err = url.PathUnescape(data)
		if err != nil {
			return nil, errors.New("invalid trust encoding")
		}
	}
	var doc struct {
		Version   string
		ID        string `json:"Id"`
		Statement json.RawMessage
	}
	if problems, err := strict.UnmarshalStrict([]byte(data), &doc); err != nil || len(problems) != 0 || len(doc.Statement) == 0 {
		return nil, errors.New("invalid trust policy")
	}
	if doc.Statement[0] == '{' {
		doc.Statement = append(append([]byte{'['}, doc.Statement...), ']')
	}
	var statements []struct {
		Sid, Effect                                                     string
		Principal, Action, Condition, Resource, NotAction, NotPrincipal json.RawMessage
	}
	if problems, err := strict.UnmarshalStrict(doc.Statement, &statements); err != nil || len(problems) != 0 || len(statements) == 0 {
		return nil, errors.New("invalid trust statements")
	}
	var ids []string
	for _, s := range statements {
		if s.Effect == "Deny" {
			continue
		}
		if s.Effect != "Allow" || len(s.NotPrincipal) != 0 {
			return nil, errors.New("invalid trust statement")
		}
		var principal map[string]json.RawMessage
		if string(s.Principal) == `"*"` {
			ids = append(ids, "*")
			continue
		}
		if problems, err := strict.UnmarshalStrict(s.Principal, &principal); err != nil || len(problems) != 0 || len(principal) == 0 {
			return nil, errors.New("unsupported trust principal")
		}
		for k, value := range principal {
			if k != "AWS" && k != "Federated" && k != "Service" {
				return nil, errors.New("unsupported trust principal")
			}
			var one string
			var many []string
			switch {
			case json.Unmarshal(value, &one) == nil && strings.TrimSpace(one) != "":
				ids = append(ids, one)
			case json.Unmarshal(value, &many) == nil && len(many) > 0:
				for _, id := range many {
					if strings.TrimSpace(id) == "" {
						return nil, errors.New("invalid principal")
					}
				}
				ids = append(ids, many...)
			default:
				return nil, errors.New("invalid principal")
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func addObservation(c *inventory.Collection, account, id, name, owner string, external bool, config map[string]string, deps ...string) *inventory.Resource {
	if id == "" || !accountNumber.MatchString(owner) {
		c.Status = inventory.Incomplete
		return nil
	}
	item := inventory.Resource{ID: id, Name: name, Ownership: "account", Evidence: []string{"caller-account"}, Config: config}
	if owner != account {
		item.Ownership = "external"
		item.OwnerAccount = owner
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
