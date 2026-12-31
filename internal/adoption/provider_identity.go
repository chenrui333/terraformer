// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"cmp"
	"encoding/json"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/internal/sorting"
)

// arn returns the scope of a regional ARN, up to and including the colon
// before its resource.
//
//go:noinline
func (s scope) arn(service string) string {
	return "arn:" + inventory.AWSPartition(s.Region) + ":" + service + ":" + s.Region + ":" + s.Account + ":"
}

// directKey rejects the ARN of a sibling object, which scope checks accept.
func (i *instance) directKey(typ string, s scope) (string, error) {
	id := i.Attributes.ID
	service, kind := "ec2", ""
	switch typ {
	case "aws_internet_gateway":
		kind = "internet-gateway/"
	case "aws_vpc_endpoint":
		kind = "vpc-endpoint/"
	case "aws_network_acl":
		kind = "network-acl/"
	case "aws_route_table":
		kind = "route-table/"
	case "aws_vpc_dhcp_options":
		kind = "dhcp-options/"
	case "aws_ec2_managed_prefix_list":
		kind = "prefix-list/"
	case "aws_ec2_transit_gateway":
		kind = "transit-gateway/"
	case "aws_ec2_transit_gateway_route_table":
		kind = "transit-gateway-route-table/"
	case "aws_flow_log":
		kind = "vpc-flow-log/"
	case "aws_vpc_endpoint_service":
		kind = "vpc-endpoint-service/"
	case "aws_ec2_transit_gateway_vpc_attachment", "aws_ec2_transit_gateway_peering_attachment":
		kind = "transit-gateway-attachment/"
	case "aws_efs_file_system":
		service, kind = "elasticfilesystem", "file-system/"
	case "aws_efs_access_point":
		service, kind = "elasticfilesystem", "access-point/"
	case "aws_eks_cluster":
		service, kind = "eks", "cluster/"
	case "aws_backup_vault":
		service, kind = "backup", "backup-vault:"
	case "aws_backup_plan":
		service, kind = "backup", "backup-plan:"
	case "aws_db_parameter_group":
		service, kind = "rds", "pg:"
	case "aws_rds_cluster_parameter_group":
		service, kind = "rds", "cluster-pg:"
	case "aws_cloudwatch_event_bus":
		service, kind = "events", "event-bus/"
	case "aws_scheduler_schedule_group":
		service, kind = "scheduler", "schedule-group/"
	case "aws_s3_bucket":
		// Bucket ARNs name neither an account nor a region.
		return id, i.unscopedKey(typ, "arn:"+inventory.AWSPartition(s.Region)+":s3:::"+id)
	case "aws_api_gateway_rest_api":
		return id, i.unscopedKey(typ, "arn:"+inventory.AWSPartition(s.Region)+":apigateway:"+s.Region+"::/restapis/"+id)
	case "aws_apigatewayv2_api":
		return id, i.unscopedKey(typ, "arn:"+inventory.AWSPartition(s.Region)+":apigateway:"+s.Region+"::/apis/"+id)
	case "aws_cloudtrail", "aws_kinesis_stream":
		// An import by name leaves the name as the state ID.
		if !validID(typ, id) && validID(typ, i.Attributes.ARN) && strings.HasSuffix(i.Attributes.ARN, "/"+id) {
			return i.Attributes.ARN, nil
		}
		return id, nil
	case "aws_kms_key":
		// The importer accepts a key ARN and leaves it as the state ID.
		service, kind = "kms", "key/"
		id = strings.TrimPrefix(id, s.arn(service)+kind)
	case "aws_eks_node_group", "aws_eks_fargate_profile", "aws_autoscaling_group", "aws_eks_addon", "aws_eks_identity_provider_config":
		return i.generatedKey(typ, s)
	default:
		return id, nil
	}
	if validID(typ, id) && conflicts(i.Attributes.ARN, s.arn(service)+kind+id) {
		return "", conflict
	}
	return id, nil
}

// settingKey returns the ID of a setting whose state also has an ARN. The ARN is
// optional, but one that differs in any part names another object. The scope
// also counts for an ID that this version cannot read.
func (i *instance) settingKey(typ, raw string, s scope, partition *string) (string, error) {
	id := i.Attributes.ID
	if raw == "" {
		return id, nil
	}
	arn := strings.SplitN(raw, ":", 6)
	if len(arn) != 6 {
		return "", conflict
	}
	service, region, kind, name := "", s.Region, "", id
	switch typ {
	case "aws_cloudfront_function":
		service, region, kind = "cloudfront", "", "function/"
	case "aws_cloudfront_key_value_store":
		service, region, kind = "cloudfront", "", "key-value-store/"
	case "aws_route53_resolver_firewall_domain_list":
		service, kind = "route53resolver", "firewall-domain-list/"
	case "aws_route53_resolver_dnssec_config":
		// This ARN has the VPC instead of the ID.
		service, kind, name = "route53resolver", "resolver-dnssec-config/", i.Attributes.ResourceID
		if !validID("aws_vpc", name) {
			name = ""
		}
	case "aws_ec2_transit_gateway_policy_table":
		service, kind = "ec2", "transit-gateway-policy-table/"
	case "aws_backup_vault_policy", "aws_backup_vault_notifications":
		service, kind = "backup", "backup-vault:"
	case "aws_db_proxy_default_target_group":
		// AWS generates the names in these three ARNs. Nothing else has them.
		service, kind = "rds", "target-group:"
		name = strings.TrimPrefix(arn[5], kind)
	case "aws_db_proxy":
		service, kind = "rds", "db-proxy:"
		name = strings.TrimPrefix(arn[5], kind)
	case "aws_db_proxy_endpoint":
		service, kind = "rds", "db-proxy-endpoint:"
		name = strings.TrimPrefix(arn[5], kind)
	case "aws_docdb_cluster", "aws_neptune_cluster":
		service, kind = "rds", "cluster:"
	case "aws_docdb_cluster_instance", "aws_neptune_cluster_instance":
		service, kind = "rds", "db:"
	case "aws_redshift_cluster":
		service, kind = "redshift", "cluster:"
	case "aws_dms_replication_subnet_group":
		service, kind = "dms", "subgrp:"
	case "aws_lambda_event_source_mapping":
		service, kind = "lambda", "event-source-mapping:"
	case "aws_route53_resolver_firewall_rule_group":
		service, kind = "route53resolver", "firewall-rule-group/"
	case "aws_route53_resolver_query_log_config":
		service, kind = "route53resolver", "resolver-query-log-config/"
	}
	if arn[0] != "arn" || !s.acceptPartition(arn[1], partition) || arn[2] != service || arn[3] != region || arn[4] != s.Account {
		return "", conflict
	}
	if validID(typ, id) && (name == "" || arn[5] != kind+name) {
		return "", conflict
	}
	return id, nil
}

// unscopedKey checks an ARN that names no account.
func (i *instance) unscopedKey(typ, want string) error {
	if validID(typ, i.Attributes.ID) && conflicts(i.Attributes.ARN, want) {
		return conflict
	}
	return nil
}

// These ARNs contain a generated part, which the state ID does not record.
func (i *instance) generatedKey(typ string, s scope) (string, error) {
	id := i.Attributes.ID
	if i.Attributes.ARN == "" || !validID(typ, id) {
		return id, nil
	}
	prefix, suffix := s.arn("autoscaling")+"autoScalingGroup:", ":autoScalingGroupName/"+id
	if typ != "aws_autoscaling_group" {
		kind, infix := "nodegroup/", "/"
		switch typ {
		case "aws_eks_fargate_profile":
			kind = "fargateprofile/"
		case "aws_eks_addon":
			kind = "addon/"
		case "aws_eks_identity_provider_config":
			kind, infix = "identityproviderconfig/", "/oidc/"
		}
		prefix, suffix = s.arn("eks")+kind+strings.Replace(id, ":", infix, 1)+"/", ""
	}
	generated, ok := strings.CutPrefix(i.Attributes.ARN, prefix)
	generated, scoped := strings.CutSuffix(generated, suffix)
	if !ok || !scoped || generated == "" || strings.ContainsAny(generated, "/:") {
		return "", conflict
	}
	return id, nil
}

var (
	queueName = lazyregexp.New(`^(?:[A-Za-z0-9_-]{1,80}|[A-Za-z0-9_-]{1,75}\.fifo)$`)
	queueHost = lazyregexp.New(`^(?:sqs(?:-fips)?\.([a-z0-9-]+)|(?:([a-z0-9-]+)\.)?queue)\.([a-z0-9.-]+)$`)
)

// Standard and dual-stack endpoint suffixes from the AWS SDK partition data.
var queueSuffixes = map[string][2]string{
	"aws":        {"amazonaws.com", "api.aws"},
	"aws-us-gov": {"amazonaws.com", "api.aws"},
	"aws-cn":     {"amazonaws.com.cn", "api.amazonwebservices.com.cn"},
	"aws-eusc":   {"amazonaws.eu", "api.amazonwebservices.eu"},
	"aws-iso":    {"c2s.ic.gov", "api.aws.ic.gov"},
	"aws-iso-b":  {"sc2s.sgov.gov", "api.aws.scloud"},
	"aws-iso-e":  {"cloud.adc-e.uk", "api.cloud-aws.adc-e.uk"},
	"aws-iso-f":  {"csp.hci.ic.gov", "api.aws.hci.ic.gov"},
}

// queueARN resolves a queue URL on an AWS-operated regional endpoint. Custom
// and interface endpoints return "": their names do not prove an account's
// queue, even if the path looks like one.
func queueARN(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" {
		return ""
	}
	port := map[string]string{"https": "443", "http": "80"}[u.Scheme]
	if port == "" || u.Port() != "" && u.Port() != port {
		return ""
	}
	host := queueHost.FindStringSubmatch(strings.ToLower(u.Hostname()))
	path := strings.Split(u.Path, "/")
	if host == nil || len(path) != 3 || path[0] != "" || !accountPattern.MatchString(path[1]) || !queueName.MatchString(path[2]) {
		return ""
	}
	legacy := host[1] == ""
	// The first region predates the regional form of the legacy name.
	region := cmp.Or(host[1], host[2], "us-east-1")
	partition := inventory.AWSPartition(region)
	suffixes := queueSuffixes[partition]
	switch host[3] {
	case suffixes[0]:
	case suffixes[1]:
		if legacy {
			return ""
		}
	case "amazonaws.com":
		// AWS documents the legacy Chinese names under this suffix too.
		if !legacy || partition != "aws-cn" {
			return ""
		}
	default:
		return ""
	}
	return scope{Account: path[1], Region: region}.arn("sqs") + path[2]
}

// The remaining functions project one state object to an inventory key. They
// return a conflict only if two fields that resolve name different objects.
// An object that cannot be resolved is unsupported and must not stop the
// review of others.

// Every provider version records the queue URL as the ID. Recent versions
// repeat it in url and in the resource identity.
func (i *instance) queueKey(attribute, identity string, s scope) (string, error) {
	key := queueARN(i.Attributes.ID)
	if key == "" {
		return "", nil
	}
	resolved := true
	for _, value := range []string{attribute, identity} {
		if value == "" {
			continue
		}
		other := queueARN(value)
		if conflicts(other, key) {
			return "", conflict
		}
		resolved = resolved && other != ""
	}
	if conflicts(i.Attributes.ARN, key) {
		return "", conflict
	}
	name, ok := strings.CutPrefix(key, s.arn("sqs"))
	if !ok || !resolved || conflicts(i.Attributes.Name, name) || conflicts(i.Identity.Name, name) {
		return "", nil
	}
	return key, nil
}

// busName resolves the name or ARN that a rule can use for its bus. A bus in
// another account or region does not resolve: its rules live in that scope.
func (s scope) busName(raw string) (string, bool) {
	if strings.HasPrefix(raw, "arn:") {
		return strings.CutPrefix(raw, s.arn("events")+"event-bus/")
	}
	return cmp.Or(raw, "default"), true
}

// The ID is RULE on the default bus and BUS/RULE otherwise. The provider
// copies a configured bus ARN into the ID instead of the bus name, even for
// the default bus. Provider versions before 3.0 record no bus.
func (i *instance) ruleKey(attribute string, s scope) (string, error) {
	id := i.Attributes.ID
	end := strings.LastIndexByte(id, '/')
	if end == 0 {
		return "", nil
	}
	bus, ok := s.busName(id[:max(end, 0)])
	recorded, known := s.busName(attribute)
	rule := id[end+1:]
	key := rule
	if bus != "default" {
		key = bus + "/" + rule
	}
	if !ok || !known || !validID("aws_cloudwatch_event_rule", key) {
		return "", nil
	}
	if attribute != "" && recorded != bus || conflicts(i.Attributes.ARN, s.arn("events")+"rule/"+key) {
		return "", conflict
	}
	if conflicts(i.Attributes.Name, rule) || conflicts(i.Identity.Name, rule) {
		return "", nil
	}
	return key, nil
}

// The provider records only the policy name as the ID and always reads by
// group and name. Terraformer seeds GROUP/NAME before the importer splits it.
func (i *instance) scalingPolicyKey(group, identity string, s scope) (string, error) {
	id, name := i.Attributes.ID, i.Attributes.Name
	if group == "" || name == "" && strings.HasPrefix(id, group+"/") {
		return "", nil // A name can itself contain a slash.
	}
	if conflicts(identity, group) {
		return "", conflict
	}
	name = cmp.Or(name, id)
	if id != name && id != group+"/"+name || conflicts(i.Identity.Name, name) {
		return "", nil
	}
	prefix, suffix := s.arn("autoscaling")+"scalingPolicy:", "autoScalingGroupName/"+group+":policyName/"+name
	if i.Attributes.ARN == "" {
		// identity ignores this component. It is not part of a match.
		return prefix + "unrecorded:" + suffix, nil
	}
	if !validID("aws_autoscaling_policy", i.Attributes.ARN) {
		return "", nil
	}
	rest, scoped := strings.CutPrefix(i.Attributes.ARN, prefix)
	_, recorded, _ := strings.Cut(rest, ":")
	if !scoped || recorded != suffix {
		return "", conflict
	}
	return i.Attributes.ARN, nil
}

// A target can be registered once per port. Match only a port recorded in
// state: an omitted port means the group's default, which the observation
// does not distinguish from an override. Lambda targets have no port.
func (i *instance) registrationKey(a, p *parts, s scope, partition *string) (string, error) {
	if a.TargetGroup == "" || a.Target == "" || !s.acceptARN(a.TargetGroup, partition) {
		return "", nil
	}
	id := identity("aws_lb_target_group_attachment", strings.TrimRight(i.Attributes.ID, ",")).id
	target, recorded := canonicalTarget(a.Target), strings.Split(id, ",")
	if conflicts(p.TargetGroup, a.TargetGroup) || conflicts(canonicalTarget(p.Target), target) ||
		len(recorded) > 1 && (recorded[0] != a.TargetGroup || recorded[1] != target) {
		return "", conflict
	}
	key := a.TargetGroup + "," + target
	if a.Port != 0 {
		key += "," + strconv.Itoa(a.Port)
	}
	if a.TargetZone != "" {
		if a.Port == 0 {
			key += ","
		}
		key += "," + a.TargetZone
	}
	// Before 6.33 the provider generated a unique suffix instead.
	if id != key && !strings.HasPrefix(id, a.TargetGroup+"-") ||
		p.Port != 0 && p.Port != a.Port || conflicts(p.TargetZone, a.TargetZone) ||
		a.QUIC != "" || p.QUIC != "" || a.Port == 0 && !strings.Contains(a.Target, ":lambda:") {
		return "", nil
	}
	return key, nil
}

// canonicalTarget gives equal IP addresses one spelling. Other targets are
// instance IDs or ARNs, which have only one.
func canonicalTarget(target string) string {
	if address, err := netip.ParseAddr(target); err == nil {
		return address.String()
	}
	return target
}

// unzoned drops an observed zone from a registration key. AWS detects the
// zone of an address in the VPC, so state can omit it.
func unzoned(k key) (key, bool) {
	if k.typ != "aws_lb_target_group_attachment" {
		return key{}, false
	}
	part := strings.Split(k.id, ",")
	if len(part) != 4 {
		return key{}, false
	}
	return key{k.typ, strings.TrimSuffix(strings.Join(part[:3], ","), ",")}, true
}

// registrations counts the observations that a state without a zone could
// describe. It cannot identify one of several.
func registrations(col *inventory.Collection) map[key]int {
	if col.Type != "aws_lb_target_group_attachment" {
		return nil
	}
	counts := make(map[key]int, len(col.Resources))
	for _, r := range col.Resources {
		k := identity(col.Type, r.ID)
		if base, ok := unzoned(k); ok {
			k = base
		}
		counts[k]++
	}
	return counts
}

func (c *comparison) claim(k key, counts map[key]int) []Owner {
	base, zoned := unzoned(k)
	if !zoned {
		if counts[k] > 1 {
			return nil
		}
		owners := c.owners[k]
		delete(c.owners, k)
		return owners
	}
	owners := c.owners[k]
	delete(c.owners, k)
	if counts[base] == 1 && len(c.owners[base]) > 0 {
		owners = append(owners, c.owners[base]...)
		delete(c.owners, base)
		sorting.StableFunc(owners, func(a, b Owner) int { return cmp.Compare(a.State, b.State) })
	}
	return owners
}

// serviceOf reduces an endpoint permission to the service that grants it.
func serviceOf(k key) key {
	service, _, _ := strings.Cut(k.id, "/")
	return key{k.typ, service}
}

// unresolvedClaims reports which rows a state object in this scope could mean
// but not prove, including rows with a proved owner. Call it before any claim
// is consumed.
func (c *comparison) unresolvedClaims(col *inventory.Collection, counts map[key]int) func(key) bool {
	mayClaim, current := c.report.mayClaim(col.Type), snapshotScope(&c.snapshot)
	unjoined := c.unjoinedClaims(col, counts)
	return func(k key) bool { return mayClaim(current, k) || unjoined(k) }
}

// unjoinedClaims covers claims with a valid key that fits no single row.
func (c *comparison) unjoinedClaims(col *inventory.Collection, counts map[key]int) func(key) bool {
	switch col.Type {
	case "aws_lb_target_group_attachment":
		// Several registrations fit a state that omits the zone.
		return func(k key) bool {
			if base, ok := unzoned(k); ok {
				k = base
			}
			return counts[k] > 1 && len(c.owners[k]) > 0
		}
	case "aws_vpc_endpoint_service_allowed_principal":
		// An unobserved claim can have a permission type that this version
		// does not know. The digest then matches no row of the same service.
		services := make(map[key]bool)
		for k := range c.owners {
			if _, count := observedVariants(col, []string{k.id}); k.typ == col.Type && count == 0 {
				services[serviceOf(k)] = true
			}
		}
		return func(k key) bool { return services[serviceOf(k)] }
	}
	return func(key) bool { return false }
}

// The provider requires one permission per service and principal, and reads
// by that pair. The recorded ID is a permission ID, or a hash before 4.0.
func (i *instance) permissionKey(service, principal string) (string, error) {
	if service == "" || principal == "" {
		return "", nil
	}
	if rest, ok := strings.CutPrefix(i.Attributes.ID, "a-"); ok && !strings.HasPrefix(rest, service) {
		return "", nil
	}
	// State lacks the permission type included in the inventory digest.
	for _, kind := range []string{"vpc-endpoint", "transit-gateway-attachment", ""} {
		i.variants = append(i.variants, memberKey(service, kind+"/"+principal))
	}
	return i.variants[0], nil
}

// observedVariants counts the keys present in a normalized collection and
// returns the last. Two permissions for one principal are ambiguous, as they
// are to the provider.
func observedVariants(col *inventory.Collection, variants []string) (found string, count int) {
	for _, id := range variants {
		if _, ok := slices.BinarySearchFunc(col.Resources, id, func(r inventory.Resource, id string) int { return cmp.Compare(r.ID, id) }); ok {
			found = id
			count++
		}
	}
	return found, count
}

// observedVariant prefers the permission ID, which state records too. It names
// one permission even if this version does not know its type.
func (c *comparison) observedVariant(typ, permission string, variants []string) string {
	for n := range c.snapshot.Collections {
		if col := &c.snapshot.Collections[n]; col.Type == typ {
			service := serviceOf(key{typ, variants[0]})
			for i := range col.Resources {
				if r := &col.Resources[i]; permission != "" && r.Name == permission && serviceOf(key{typ, r.ID}) == service {
					return r.ID
				}
			}
			switch found, count := observedVariants(col, variants); count {
			case 0:
			case 1:
				return found
			default:
				return ""
			}
		}
	}
	return variants[0]
}

// The function name in the ID is spelled as configured, so it can be an ARN.
// One that already has a qualifier, or is shortened, is left to the provider.
func (i *instance) functionURLKey(function, qualifier string, s scope) (string, error) {
	prefix := s.arn("lambda") + "function:"
	id := strings.TrimPrefix(i.Attributes.ID, prefix)
	if !validID("aws_lambda_function_url", id) {
		return "", nil
	}
	name, alias, _ := strings.Cut(id, "/")
	if conflicts(qualifier, alias) || conflicts(function, prefix+name) && (alias == "" || function != prefix+name+":"+alias) {
		return "", conflict
	}
	return id, nil
}

// functionConfigKey reads a state ID of FUNCTION, separator and QUALIFIER. The
// function is spelled as configured, so it can be an ARN. A partial ARN stays
// unresolved. The unpublished version is the function without a qualifier.
func (i *instance) functionConfigKey(typ, separator, joined, function, qualifier string, s scope) (string, error) {
	prefix := s.arn("lambda") + "function:"
	key, version, qualified := strings.Cut(strings.TrimPrefix(i.Attributes.ID, prefix), separator)
	if !validID("aws_lambda_function", key) || qualified != (version != "") {
		return "", nil
	}
	if conflicts(strings.TrimPrefix(function, prefix), key) || conflicts(qualifier, version) {
		return "", conflict
	}
	if qualified && version != "$LATEST" {
		key += joined + version
	}
	if !validID(typ, key) {
		return "", nil
	}
	return key, nil
}

// joinedKey checks an ID against the attributes that the provider joins to it.
func joinedKey(id, separator, first, second string) (string, error) {
	one, two, _ := strings.Cut(id, separator)
	if conflicts(first, one) || conflicts(second, two) {
		return "", conflict
	}
	return id, nil
}

// Application Auto Scaling state records only the resource ID of a target and
// only the name of a policy. Several targets or policies can share either, so
// the key also needs the namespace and dimension that the provider reads by.
func (i *instance) scalingKey(typ string, a, p *parts, s scope) (string, error) {
	if a.Namespace == "" || a.Scaled == "" || a.Dimension == "" {
		return "", nil
	}
	if conflicts(p.Namespace, a.Namespace) || conflicts(p.Scaled, a.Scaled) || conflicts(p.Dimension, a.Dimension) {
		return "", conflict
	}
	key, native := a.Namespace+"/"+a.Scaled+"/"+a.Dimension, a.Scaled
	if typ == "aws_appautoscaling_policy" {
		native = i.Attributes.Name
		if native == "" {
			return "", nil
		}
		key += "/" + native
		// The ARN names everything but the dimension.
		suffix := ":resource/" + a.Namespace + "/" + a.Scaled + ":policyName/" + native
		if conflicts(i.Identity.Name, native) || i.Attributes.ARN != "" && (!strings.HasPrefix(i.Attributes.ARN, s.arn("autoscaling")+"scalingPolicy:") || !strings.HasSuffix(i.Attributes.ARN, suffix)) {
			return "", conflict
		}
	}
	// Terraformer seeds the import ID, which the provider then shortens.
	if id := i.Attributes.ID; id != native && id != key {
		return "", conflict
	}
	return key, nil
}

var groupRuleTypes = map[string]string{
	"ingress": "aws_vpc_security_group_ingress_rule",
	"egress":  "aws_vpc_security_group_egress_rule",
}

func (c *comparison) scansGroupRules() bool {
	for _, typ := range groupRuleTypes {
		if _, ok := c.coverage[typ]; ok {
			return true
		}
	}
	return false
}

// groupRule reads the types that an aws_security_group_rule can mean and the
// ID of its one rule. The provider records no ID if the resource has several
// sources, each of which is a separate rule.
func (i *instance) groupRule(raw []byte) (types []string, id string) {
	var projection struct {
		Attributes struct {
			Type string `json:"type"`
			Rule string `json:"security_group_rule_id"`
		} `json:"attributes"`
	}
	if json.Unmarshal(raw, &projection) != nil || groupRuleTypes[projection.Attributes.Type] == "" {
		return []string{groupRuleTypes["ingress"], groupRuleTypes["egress"]}, ""
	}
	return []string{groupRuleTypes[projection.Attributes.Type]}, projection.Attributes.Rule
}

// observes reports whether the snapshot has a row, in a scan of any status.
func (c *comparison) observes(k key) bool {
	for n := range c.snapshot.Collections {
		if col := &c.snapshot.Collections[n]; col.Type == k.typ {
			_, count := observedVariants(col, []string{k.id})
			return count != 0
		}
	}
	return false
}

// recordControl keeps the ID of an object that a type of the AWSCC provider or
// aws_cloudcontrolapi_resource owns. Both manage the objects of this provider
// under type names of CloudFormation.
func (c *comparison) recordControl(at slot, raw []byte) {
	var projection struct {
		Attributes struct {
			ID string `json:"id"`
		} `json:"attributes"`
	}
	if json.Unmarshal(raw, &projection) != nil || projection.Attributes.ID == "" {
		return
	}
	if c.controlled == nil {
		c.controlled = make(map[string][]slot)
	}
	names := inventory.PhysicalNames(projection.Attributes.ID)
	for _, name := range slices.Compact(names[:]) {
		c.controlled[name] = append(c.controlled[name], at)
	}
}

// controlClaims marks the rows that a Cloud Control type could own. Nobody has
// compared the types, so this is a doubt and not an owner.
func (c *comparison) controlClaims(col *inventory.Collection) {
	if len(c.controlled) == 0 {
		return
	}
	for i := range col.Resources {
		r := &col.Resources[i]
		if r.OwnerAccount != "" {
			continue
		}
		for _, id := range inventory.PhysicalIDs(col.Type, r) {
			for _, name := range inventory.PhysicalNames(id) {
				for _, at := range c.controlled[name] {
					if name != "" {
						c.unresolve(at, partial{snapshotScope(&c.snapshot), col.Type, hint("id", identity(col.Type, r.ID).id)})
					}
				}
			}
		}
	}
}

// unresolve records what an object could mean but does not prove.
//
//go:noinline
func (c *comparison) unresolve(at slot, claims ...partial) {
	if c.report.unresolved == nil {
		c.report.unresolved = make(map[partial][]slot)
	}
	for _, p := range claims {
		c.report.unresolved[p] = append(c.report.unresolved[p], at)
	}
}
