// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	gatewayschemas "github.com/aws/aws-sdk-go-v2/service/apigateway/schemas"
	gatewaytypes "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancing"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamschemas "github.com/aws/aws-sdk-go-v2/service/iam/schemas"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/redshift"
	redshifttypes "github.com/aws/aws-sdk-go-v2/service/redshift/types"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	waftypes "github.com/aws/aws-sdk-go-v2/service/wafv2/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	for _, kind := range []string{"aws_docdb_cluster", "aws_neptune_cluster"} {
		registerInventory(kind, "rds:DescribeDBClusters", inventoryDocumentClusters)
		registerInventory(kind+"_instance", "rds:DescribeDBInstances", inventoryDocumentInstances)
	}
	registerInventory("aws_redshift_cluster", "redshift:DescribeClusters", inventoryRedshift)
	registerInventory("aws_api_gateway_rest_api", "apigateway:GET", inventoryRestAPIs)
	registerInventory("aws_apigatewayv2_api", "apigateway:GET", inventoryV2APIs)
	registerInventory("aws_elb", "elasticloadbalancing:DescribeLoadBalancers", inventoryClassicBalancers)
	registerInventory("aws_wafv2_web_acl", "wafv2:ListWebACLs", inventoryWAF)
	registerInventory("aws_wafv2_ip_set", "wafv2:ListIPSets", inventoryWAF)
	registerInventory("aws_iam_account_password_policy", "iam:GetAccountPasswordPolicy", inventoryPasswordPolicy)
}

// documentEngine returns the RDS engine that holds the databases of a type.
func documentEngine(kind string) string {
	if strings.HasPrefix(kind, "aws_docdb_") {
		return "docdb"
	}
	return "neptune"
}

func documentFilter(kind string) []rdstypes.Filter {
	return []rdstypes.Filter{{Name: aws.String("engine"), Values: []string{documentEngine(kind)}}}
}

func inventoryDocumentClusters(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeDBClusters(ctx, &rds.DescribeDBClustersInput{Marker: token, Filters: documentFilter(c.Type)})
		if err != nil {
			return nil, err
		}
		if p.DBClusters == nil {
			return nil, errDataShape
		}
		for i := range p.DBClusters {
			v := &p.DBClusters[i]
			name := aws.ToString(v.DBClusterIdentifier)
			if aws.ToString(v.Engine) != documentEngine(c.Type) || !computeID(c.Type, name) || !seen.first(name) {
				return nil, errDataShape
			}
			fields := map[string]string{}
			inventory.SetOptional(fields, "engine_version", aws.ToString(v.EngineVersion), false)
			inventory.SetOptional(fields, "parameter_group", aws.ToString(v.DBClusterParameterGroup), false)
			// Only the I/O-Optimized type is reported, never the standard one.
			inventory.SetOptional(fields, "storage_type", aws.ToString(v.StorageType), true)
			inventory.SetOptional(fields, "network_type", aws.ToString(v.NetworkType), false)
			inventory.SetOptional(fields, "enabled_log_exports", dataSet(v.EnabledCloudwatchLogsExports), len(v.EnabledCloudwatchLogsExports) == 0)
			dataBool(fields, "encrypted", v.StorageEncrypted)
			dataBool(fields, "deletion_protection", v.DeletionProtection)
			dataInt(fields, "port", v.Port, false)
			dataInt(fields, "backup_retention_period", v.BackupRetentionPeriod, false)
			var scaling rdstypes.ServerlessV2ScalingConfigurationInfo
			if v.ServerlessV2ScalingConfiguration != nil {
				scaling = *v.ServerlessV2ScalingConfiguration
			}
			dataFloat(fields, "serverless_min_capacity", scaling.MinCapacity, v.ServerlessV2ScalingConfiguration == nil)
			dataFloat(fields, "serverless_max_capacity", scaling.MaxCapacity, v.ServerlessV2ScalingConfiguration == nil)
			if c.Type == "aws_neptune_cluster" {
				dataBool(fields, "iam_database_authentication_enabled", v.IAMDatabaseAuthenticationEnabled)
				dataBool(fields, "copy_tags_to_snapshot", v.CopyTagsToSnapshot)
			}
			r := s.observe(name, v.DBClusterArn, "rds", "cluster:"+name, true, fields)
			r.VetControllers(rdsTagMap(v.TagList))
			checkDocumentDB(r, v.Status)
			for _, member := range v.DBClusterMembers {
				dataLink(r, "member", c.Type+"_instance", aws.ToString(member.DBInstanceIdentifier))
			}
			for _, group := range v.VpcSecurityGroups {
				dataLink(r, "security-group", "aws_security_group", aws.ToString(group.VpcSecurityGroupId))
			}
			if r.Ownership != "external" {
				dataKey(r, "encryption-key", v.KmsKeyId)
			}
		}
		return p.Marker, nil
	})
}

// checkDocumentDB needs the settled status. RDS also reports states in which the
// next read can differ, or in which somebody already deletes the database.
func checkDocumentDB(r *inventory.Resource, status *string) {
	if r.Ownership == "account" && aws.ToString(status) != "available" {
		r.Ownership, r.Evidence = "unknown", []string{"database-not-ready"}
	}
}

func inventoryDocumentInstances(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*rdsSDKReader)(rds.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{Marker: token, Filters: documentFilter(c.Type)})
		if err != nil {
			return nil, err
		}
		if p.DBInstances == nil {
			return nil, errDataShape
		}
		for i := range p.DBInstances {
			v := &p.DBInstances[i]
			name, cluster := aws.ToString(v.DBInstanceIdentifier), aws.ToString(v.DBClusterIdentifier)
			if aws.ToString(v.Engine) != documentEngine(c.Type) || cluster == "" || !computeID(c.Type, name) || !seen.first(name) {
				return nil, errDataShape
			}
			fields := map[string]string{"cluster_identifier": cluster}
			inventory.SetOptional(fields, "engine_version", aws.ToString(v.EngineVersion), false)
			inventory.SetOptional(fields, "instance_class", aws.ToString(v.DBInstanceClass), false)
			dataInt(fields, "promotion_tier", v.PromotionTier, false)
			dataBool(fields, "auto_minor_version_upgrade", v.AutoMinorVersionUpgrade)
			if c.Type == "aws_docdb_cluster_instance" {
				dataBool(fields, "copy_tags_to_snapshot", v.CopyTagsToSnapshot)
				dataBool(fields, "performance_insights_enabled", v.PerformanceInsightsEnabled)
			} else {
				dataBool(fields, "publicly_accessible", v.PubliclyAccessible)
				if len(v.DBParameterGroups) == 1 {
					inventory.SetOptional(fields, "parameter_group", aws.ToString(v.DBParameterGroups[0].DBParameterGroupName), false)
				}
			}
			r := s.observe(name, v.DBInstanceArn, "rds", "db:"+name, true, fields)
			// Neptune can add readers by itself, like Aurora.
			if strings.HasPrefix(name, "application-autoscaling-") {
				dataServiceOwned(r)
			}
			r.VetControllers(rdsTagMap(v.TagList))
			checkDocumentDB(r, v.DBInstanceStatus)
			dataLink(r, "cluster", strings.TrimSuffix(c.Type, "_instance"), cluster)
			if r.Ownership != "external" {
				dataKey(r, "encryption-key", v.KmsKeyId)
			}
		}
		return p.Marker, nil
	})
}

func inventoryRedshift(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*redshiftSDKReader)(redshift.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeClusters(ctx, &redshift.DescribeClustersInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.Clusters == nil {
			return nil, errDataShape
		}
		for i := range p.Clusters {
			v := &p.Clusters[i]
			name := aws.ToString(v.ClusterIdentifier)
			if !computeID(c.Type, name) || !seen.first(name) {
				return nil, errDataShape
			}
			fields := map[string]string{}
			for field, value := range map[string]*string{"node_type": v.NodeType, "cluster_version": v.ClusterVersion, "maintenance_track_name": v.MaintenanceTrackName, "multi_az": v.MultiAZ} {
				inventory.SetOptional(fields, field, aws.ToString(value), false)
			}
			dataInt(fields, "number_of_nodes", v.NumberOfNodes, false)
			dataInt(fields, "automated_snapshot_retention_period", v.AutomatedSnapshotRetentionPeriod, false)
			dataInt(fields, "manual_snapshot_retention_period", v.ManualSnapshotRetentionPeriod, false)
			dataBool(fields, "encrypted", v.Encrypted)
			dataBool(fields, "publicly_accessible", v.PubliclyAccessible)
			dataBool(fields, "enhanced_vpc_routing", v.EnhancedVpcRouting)
			dataBool(fields, "allow_version_upgrade", v.AllowVersionUpgrade)
			if v.Endpoint != nil {
				dataInt(fields, "port", v.Endpoint.Port, false)
			}
			if len(v.ClusterParameterGroups) == 1 {
				inventory.SetOptional(fields, "parameter_group", aws.ToString(v.ClusterParameterGroups[0].ParameterGroupName), false)
			}
			// The namespace ARN is the only one in the response.
			r := s.observe(name, v.ClusterNamespaceArn, "redshift", "namespace:", aws.ToString(v.ClusterStatus) == "available", fields)
			r.VetControllers(tagMap(v.Tags, func(t *redshifttypes.Tag) (*string, *string) { return t.Key, t.Value }))
			dataLink(r, "vpc", "aws_vpc", aws.ToString(v.VpcId))
			for _, group := range v.VpcSecurityGroups {
				dataLink(r, "security-group", "aws_security_group", aws.ToString(group.VpcSecurityGroupId))
			}
			if r.Ownership != "external" {
				dataKey(r, "encryption-key", v.KmsKeyId)
				for _, role := range v.IamRoles {
					dataRole(r, role.IamRoleArn)
				}
			}
		}
		return p.Marker, nil
	})
}

func inventoryRestAPIs(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	var flags sdkFlags
	client := apigateway.NewFromConfig(cfg, func(o *apigateway.Options) { o.Protocol = flags.wrap(o.Protocol) })
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.GetRestApis(ctx, &apigateway.GetRestApisInput{Position: token})
		if err != nil {
			return nil, err
		}
		if p.Items == nil {
			return nil, errDataShape
		}
		for i := range p.Items {
			// The list also returns the resource policy. Never copy it.
			v := &p.Items[i]
			id := aws.ToString(v.Id)
			if !computeID(c.Type, id) || !seen.first(id) {
				return nil, errDataShape
			}
			fields := map[string]string{"binary_media_type_count": strconv.Itoa(len(v.BinaryMediaTypes))}
			inventory.SetOptional(fields, "api_key_source", string(v.ApiKeySource), false)
			dataInt(fields, "minimum_compression_size", v.MinimumCompressionSize, true)
			flags.set(fields, "disable_execute_api_endpoint", gatewayschemas.RestApi_disableExecuteApiEndpoint, len(p.Items), v.DisableExecuteApiEndpoint)
			if e := v.EndpointConfiguration; e != nil {
				inventory.SetOptional(fields, "endpoint_types", dataSet(e.Types), false)
				inventory.SetOptional(fields, "ip_address_type", string(e.IpAddressType), false)
			}
			// API Gateway lists only the APIs of the caller's account.
			r := addObservation(c, account, id, aws.ToString(v.Name), account, false, fields)
			r.VetControllers(v.Tags)
			networkNotReady(r, v.ApiStatus == gatewaytypes.ApiStatusAvailable)
			if e := v.EndpointConfiguration; e != nil && r.Ownership != "external" {
				computeLinks(r, "vpc-endpoint", "aws_vpc_endpoint", e.VpcEndpointIds...)
			}
		}
		return p.Position, nil
	})
}

func inventoryV2APIs(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := apigatewayv2.NewFromConfig(cfg)
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.GetApis(ctx, &apigatewayv2.GetApisInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.Items == nil {
			return nil, errDataShape
		}
		for i := range p.Items {
			v := &p.Items[i]
			id := aws.ToString(v.ApiId)
			if !computeID(c.Type, id) || !seen.first(id) {
				return nil, errDataShape
			}
			fields := map[string]string{"cors_configured": strconv.FormatBool(v.CorsConfiguration != nil)}
			inventory.SetOptional(fields, "protocol_type", string(v.ProtocolType), false)
			inventory.SetOptional(fields, "ip_address_type", string(v.IpAddressType), false)
			inventory.SetOptional(fields, "route_selection_expression", aws.ToString(v.RouteSelectionExpression), false)
			inventory.SetOptional(fields, "api_key_selection_expression", aws.ToString(v.ApiKeySelectionExpression), false)
			dataBool(fields, "disable_execute_api_endpoint", v.DisableExecuteApiEndpoint)
			// Another service, such as Lambda or App Runner, manages the API.
			r := addObservation(c, account, id, aws.ToString(v.Name), account, aws.ToBool(v.ApiGatewayManaged), fields)
			r.VetControllers(v.Tags)
		}
		return p.NextToken, nil
	})
}

func inventoryClassicBalancers(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := elasticloadbalancing.NewFromConfig(cfg)
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeLoadBalancers(ctx, &elasticloadbalancing.DescribeLoadBalancersInput{Marker: token})
		if err != nil {
			return nil, err
		}
		if p.LoadBalancerDescriptions == nil {
			return nil, errDataShape
		}
		for i := range p.LoadBalancerDescriptions {
			v := &p.LoadBalancerDescriptions[i]
			name := aws.ToString(v.LoadBalancerName)
			if !computeID(c.Type, name) || !seen.first(name) {
				return nil, errDataShape
			}
			fields := map[string]string{"listener_count": strconv.Itoa(len(v.ListenerDescriptions))}
			if scheme := aws.ToString(v.Scheme); scheme != "" {
				fields["internal"] = strconv.FormatBool(scheme == "internal")
			}
			if h := v.HealthCheck; h != nil {
				dataInt(fields, "healthy_threshold", h.HealthyThreshold, false)
				dataInt(fields, "unhealthy_threshold", h.UnhealthyThreshold, false)
				dataInt(fields, "health_check_interval", h.Interval, false)
				dataInt(fields, "health_check_timeout", h.Timeout, false)
			}
			r := addObservation(c, account, name, name, account, false, fields)
			dataNetwork(r, v.VPCId, v.Subnets, v.SecurityGroups)
		}
		return p.NextMarker, nil
	})
}

func inventoryWAF(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	// WAF keeps the objects for CloudFront in this one region.
	scopes := []waftypes.Scope{waftypes.ScopeRegional}
	if cfg.Region == "us-east-1" {
		scopes = append(scopes, waftypes.ScopeCloudfront)
	}
	s := dataScope{c, cfg.Region, account}
	client := wafv2.NewFromConfig(cfg)
	seen := computeSeen{}
	for _, scope := range scopes {
		if err := inventoryPages(ctx, c, func(token *string) (*string, error) { return s.firewallPage(ctx, client, scope, token, seen) }); err != nil {
			if len(c.Resources) != 0 || scope != waftypes.ScopeRegional {
				c.Status = inventory.Incomplete
			}
			return err
		}
	}
	return nil
}

// firewallItem observes a web ACL or IP set, whose ARN names its scope.
func (s dataScope) firewallItem(kind string, scope waftypes.Scope, id, name, arn *string, managed bool, seen computeSeen, fields map[string]string) error {
	key := aws.ToString(id)
	if !computeID(s.c.Type, key) || aws.ToString(name) == "" || !seen.first(key) {
		return errDataShape
	}
	place := map[waftypes.Scope]string{waftypes.ScopeRegional: "regional/", waftypes.ScopeCloudfront: "global/"}[scope]
	fields["scope"] = string(scope)
	r := s.observe(*name, arn, "wafv2", place+kind+"/"+*name+"/"+key, true, fields)
	r.ID = key
	if managed || strings.HasPrefix(*name, "FMManaged") {
		dataServiceOwned(r)
	}
	return nil
}

func (s dataScope) firewallPage(ctx context.Context, client *wafv2.Client, scope waftypes.Scope, token *string, seen computeSeen) (*string, error) {
	if s.c.Type == "aws_wafv2_ip_set" {
		p, err := client.ListIPSets(ctx, &wafv2.ListIPSetsInput{Scope: scope, NextMarker: token, Limit: aws.Int32(wafv2PageSize)})
		if err != nil {
			return nil, err
		}
		if p.IPSets == nil {
			return nil, errDataShape
		}
		for _, summary := range p.IPSets {
			out, err := client.GetIPSet(ctx, &wafv2.GetIPSetInput{Id: summary.Id, Name: summary.Name, Scope: scope})
			if err != nil {
				s.c.Status = inventory.Incomplete
				return nil, err
			}
			if out.IPSet == nil || aws.ToString(out.IPSet.Id) != aws.ToString(summary.Id) {
				return nil, errDataShape
			}
			// Addresses can identify people and offices. Keep their number.
			fields := map[string]string{"address_count": strconv.Itoa(len(out.IPSet.Addresses))}
			inventory.SetOptional(fields, "ip_address_version", string(out.IPSet.IPAddressVersion), false)
			if err := s.firewallItem("ipset", scope, summary.Id, summary.Name, out.IPSet.ARN, false, seen, fields); err != nil {
				return nil, err
			}
		}
		return p.NextMarker, nil
	}
	p, err := client.ListWebACLs(ctx, &wafv2.ListWebACLsInput{Scope: scope, NextMarker: token, Limit: aws.Int32(wafv2PageSize)})
	if err != nil {
		return nil, err
	}
	if p.WebACLs == nil {
		return nil, errDataShape
	}
	for _, summary := range p.WebACLs {
		out, err := client.GetWebACL(ctx, &wafv2.GetWebACLInput{Id: summary.Id, Name: summary.Name, Scope: scope})
		if err != nil {
			s.c.Status = inventory.Incomplete
			return nil, err
		}
		acl := out.WebACL
		if acl == nil || aws.ToString(acl.Id) != aws.ToString(summary.Id) {
			return nil, errDataShape
		}
		// Rules can match on secrets such as header values. Keep their number.
		fields := map[string]string{"rule_count": strconv.Itoa(len(acl.Rules))}
		if acl.Capacity > 0 {
			fields["capacity"] = strconv.FormatInt(acl.Capacity, 10)
		}
		if a := acl.DefaultAction; a != nil && (a.Allow != nil) != (a.Block != nil) {
			fields["default_action"] = map[bool]string{true: "allow", false: "block"}[a.Allow != nil]
		}
		if err := s.firewallItem("webacl", scope, summary.Id, summary.Name, acl.ARN, acl.ManagedByFirewallManager || acl.RetrofittedByFirewallManager, seen, fields); err != nil {
			return nil, err
		}
	}
	return p.NextMarker, nil
}

func inventoryPasswordPolicy(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	var flags sdkFlags
	client := (*iamSDKReader)(iam.NewFromConfig(cfg, func(o *iam.Options) { o.Protocol = flags.wrap(o.Protocol) }))
	out, err := client.GetAccountPasswordPolicy(ctx, &iam.GetAccountPasswordPolicyInput{})
	if iamResourceMissing(err) {
		return nil // The account uses the AWS default.
	}
	if err != nil {
		return err
	}
	v := out.PasswordPolicy
	if v == nil {
		return errDataShape
	}
	const id = "iam-account-password-policy"
	fields := map[string]string{}
	dataInt(fields, "minimum_password_length", v.MinimumPasswordLength, false)
	dataInt(fields, "max_password_age", v.MaxPasswordAge, true)
	dataInt(fields, "password_reuse_prevention", v.PasswordReusePrevention, true)
	dataBool(fields, "hard_expiry", v.HardExpiry)
	flags.set(fields, "allow_users_to_change_password", iamschemas.PasswordPolicy_AllowUsersToChangePassword, 1, v.AllowUsersToChangePassword)
	flags.set(fields, "require_lowercase_characters", iamschemas.PasswordPolicy_RequireLowercaseCharacters, 1, v.RequireLowercaseCharacters)
	flags.set(fields, "require_uppercase_characters", iamschemas.PasswordPolicy_RequireUppercaseCharacters, 1, v.RequireUppercaseCharacters)
	flags.set(fields, "require_numbers", iamschemas.PasswordPolicy_RequireNumbers, 1, v.RequireNumbers)
	flags.set(fields, "require_symbols", iamschemas.PasswordPolicy_RequireSymbols, 1, v.RequireSymbols)
	addObservation(c, account, id, id, account, false, fields)
	return nil
}
