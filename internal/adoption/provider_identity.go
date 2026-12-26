// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// arn returns the scope of a regional ARN, up to and including the colon
// before its resource.
func (s scope) arn(service string) string {
	return "arn:" + inventory.AWSPartition(s.Region) + ":" + service + ":" + s.Region + ":" + s.Account + ":"
}

// Types whose state ID is the last component of their ARN. Scope checks
// alone would accept the ARN of a sibling object.
func directARN(typ string) (service, prefix string) {
	switch typ {
	case "aws_internet_gateway":
		return "ec2", "internet-gateway/"
	case "aws_kms_key":
		return "kms", "key/"
	case "aws_db_parameter_group":
		return "rds", "pg:"
	case "aws_rds_cluster_parameter_group":
		return "rds", "cluster-pg:"
	case "aws_db_subnet_group":
		return "rds", "subgrp:"
	}
	return "", ""
}

var (
	queueName = regexp.MustCompile(`^(?:[A-Za-z0-9_-]{1,80}|[A-Za-z0-9_-]{1,75}\.fifo)$`)
	queueHost = regexp.MustCompile(`^(?:sqs(?:-fips)?\.([a-z0-9-]+)|(?:([a-z0-9-]+)\.)?queue)\.([a-z0-9.-]+)$`)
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
	switch u.Scheme + u.Port() {
	case "https", "https443", "http", "http80":
	default:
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

// Every provider version records the queue URL as the ID. Recent versions
// repeat it in url and in the resource identity.
func (i *instance) queueKey(attribute, identity string, s scope) (string, error) {
	id := i.Attributes.ID
	key := queueARN(id)
	for _, value := range []string{attribute, identity} {
		if conflicts(value, id) && (key == "" || queueARN(value) != key) {
			return "", conflict
		}
	}
	if key == "" {
		return "", nil
	}
	name, ok := strings.CutPrefix(key, s.arn("sqs"))
	if !ok || conflicts(i.Attributes.ARN, key) || conflicts(i.Attributes.Name, name) || conflicts(i.Identity.Name, name) {
		return "", conflict
	}
	return key, nil
}

// busName resolves the name or ARN that a rule can use for its bus. A bus in
// another account or region is a conflict: its rules live in that scope.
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
	key := id[end+1:]
	if !ok || conflicts(i.Attributes.Name, key) || conflicts(i.Identity.Name, key) {
		return "", conflict
	}
	if attribute != "" {
		if name, ok := s.busName(attribute); !ok || name != bus {
			return "", conflict
		}
	}
	if bus != "default" {
		key = bus + "/" + key
	}
	if conflicts(i.Attributes.ARN, s.arn("events")+"rule/"+key) {
		return "", conflict
	}
	return key, nil
}

// The provider records only the policy name as the ID and always reads by
// group and name. Terraformer seeds GROUP/NAME before the importer splits it.
func (i *instance) scalingPolicyKey(group, identity string, s scope) (string, error) {
	id, name := i.Attributes.ID, i.Attributes.Name
	if conflicts(identity, group) {
		return "", conflict
	}
	if group == "" || name == "" && strings.HasPrefix(id, group+"/") {
		return "", nil // A name can itself contain a slash.
	}
	name = cmp.Or(name, id)
	if id != name && id != group+"/"+name || conflicts(i.Identity.Name, name) {
		return "", conflict
	}
	prefix, suffix := s.arn("autoscaling")+"scalingPolicy:", ":autoScalingGroupName/"+group+":policyName/"+name
	if i.Attributes.ARN == "" {
		// identity ignores this component. It is not part of a match.
		return prefix + "unrecorded" + suffix, nil
	}
	rest, scoped := strings.CutPrefix(i.Attributes.ARN, prefix)
	generated, named := strings.CutSuffix(rest, suffix)
	if !scoped || !named || generated == "" || strings.Contains(generated, ":") {
		return "", conflict
	}
	return i.Attributes.ARN, nil
}

// A target can be registered once per port. Match only a port recorded in
// state: an omitted port means the group's default, which the observation
// does not distinguish from an override. Lambda targets have no port.
func (i *instance) registrationKey(a, p *parts, s scope, partition *string) (string, error) {
	if a.TargetGroup == "" || a.Target == "" {
		return "", nil
	}
	if conflicts(p.TargetGroup, a.TargetGroup) || conflicts(p.Target, a.Target) || p.Port != 0 && p.Port != a.Port ||
		conflicts(p.TargetZone, a.TargetZone) || conflicts(p.QUIC, a.QUIC) || !s.acceptARN(a.TargetGroup, partition) {
		return "", conflict
	}
	key := a.TargetGroup + "," + a.Target
	if a.Port != 0 {
		key += "," + strconv.Itoa(a.Port)
	}
	if a.TargetZone != "" {
		if a.Port == 0 {
			key += ","
		}
		key += "," + a.TargetZone
	}
	id := strings.TrimRight(i.Attributes.ID, ",")
	switch {
	case id == key:
	case strings.HasPrefix(id, key+","):
		return "", nil // The ID has parts that the provider will not read.
	case !strings.HasPrefix(id, a.TargetGroup+"-"):
		// Before 6.33 the provider generated a unique suffix instead.
		return "", conflict
	}
	if a.QUIC != "" || a.Port == 0 && !strings.Contains(a.Target, ":lambda:") {
		return "", nil
	}
	return key, nil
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
		slices.SortStableFunc(owners, func(a, b Owner) int { return cmp.Compare(a.State, b.State) })
	}
	return owners
}

// The provider requires one permission per service and principal, and reads
// by that pair. The recorded ID is a permission ID, or a hash before 4.0,
// that inventory does not observe.
func (i *instance) permissionKey(service, principal string) (string, error) {
	if service == "" || principal == "" {
		return "", nil
	}
	if rest, ok := strings.CutPrefix(i.Attributes.ID, "a-"); ok && !strings.HasPrefix(rest, service) {
		return "", conflict
	}
	// State lacks the permission type included in the inventory digest.
	for _, kind := range []string{"vpc-endpoint", "transit-gateway-attachment", ""} {
		i.variants = append(i.variants, memberKey(service, kind+"/"+principal))
	}
	return i.variants[0], nil
}

// observedVariant selects the only spelling present in the inventory. Two
// permissions for one principal are ambiguous, as they are to the provider.
func (c *comparison) observedVariant(typ string, variants []string) string {
	found := variants[0]
	matches := 0
	for _, col := range c.snapshot.Collections {
		if col.Type != typ {
			continue
		}
		for _, id := range variants {
			// Normalize sorted the resources by ID.
			if _, ok := slices.BinarySearchFunc(col.Resources, id, func(r inventory.Resource, id string) int { return cmp.Compare(r.ID, id) }); ok {
				found = id
				matches++
			}
		}
	}
	if matches > 1 {
		return ""
	}
	return found
}
