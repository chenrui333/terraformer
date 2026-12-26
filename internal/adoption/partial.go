// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"cmp"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// partial names what a state object that matches no inventory key could still
// mean: every object of the type in the scope that shares the part. An empty
// part means all of them. A scope without a region covers every region.
type partial struct {
	scope
	typ, part string
}

// hint joins components that cannot contain the separator.
func hint(components ...string) string { return strings.Join(components, "\x00") }

var (
	associationID = regexp.MustCompile(`^a-[a-z0-9]+$`)
	plainRecord   = regexp.MustCompile(`^(?:\*\.)?[a-z0-9_-]+(?:\.[a-z0-9_-]+)*$`)
	recordType    = regexp.MustCompile(`^[A-Z0-9]+$`)
)

// mayMean narrows an object only by fields that are present, valid and agree
// with each other. Anything less could mean any object of the type.
func (i *instance) mayMean(raw []byte, typ string, s scope) []partial {
	broad := []partial{{s, typ, ""}}
	if len(i.variants) > 0 {
		var exact []partial
		for _, id := range i.variants {
			exact = append(exact, partial{s, typ, hint("id", id)})
		}
		return exact
	}
	var projection struct {
		Attributes struct {
			parts
			ServiceCluster string `json:"cluster"`
		} `json:"attributes"`
		Identity parts `json:"identity"`
	}
	if json.Unmarshal(raw, &projection) != nil {
		return broad
	}
	a, p := &projection.Attributes.parts, &projection.Identity
	id, name := i.Attributes.ID, cmp.Or(i.Attributes.Name, i.Identity.Name)
	if conflicts(i.Attributes.Name, name) || conflicts(i.Identity.Name, name) {
		return broad
	}
	one := func(components ...string) []partial { return []partial{{s, typ, hint(components...)}} }
	switch typ {
	case "aws_sqs_queue":
		account, queue := queuePath(id)
		for _, value := range []string{a.URL, p.URL} {
			if otherAccount, other := queuePath(value); value != "" && (otherAccount != account || other != queue) {
				return broad
			}
		}
		if queue == "" || conflicts(name, queue) || i.Attributes.ARN != "" && !strings.HasSuffix(i.Attributes.ARN, ":"+account+":"+queue) {
			return broad
		}
		// The host does not prove a region. The path names the account.
		found := partial{scope{Account: account}, typ, hint("name", queue)}
		if account != s.Account {
			return append(broad, found)
		}
		return []partial{found}
	case "aws_cloudwatch_event_rule":
		end := strings.LastIndexByte(id, '/')
		rule := id[end+1:]
		if end == 0 || conflicts(name, rule) || !validID(typ, rule) {
			return broad
		}
		bus, known := s.busName(id[:max(end, 0)])
		recorded, ok := s.busName(a.Bus)
		if !known || !ok || a.Bus != "" && recorded != bus {
			return broad
		}
		// A readable bus would have resolved, so only the rule name is known.
		return one("name", rule)
	case "aws_autoscaling_policy":
		if i.Attributes.ARN != "" && !validID(typ, i.Attributes.ARN) || conflicts(p.Group, a.Group) {
			return broad
		}
		switch {
		case a.Group == "" && name != "" && id == name:
			return one("name", name)
		case a.Group != "" && name != "" && (id == name || id == a.Group+"/"+name):
			return one("group", a.Group, name)
		case a.Group != "" && name == "" && strings.HasPrefix(id, a.Group+"/"):
			// A name can itself contain a slash.
			return append(one("group", a.Group, id), one("group", a.Group, id[len(a.Group)+1:])...)
		}
	case "aws_autoscaling_schedule":
		if id != "" && a.Group != "" {
			return one("group", a.Group, id)
		}
		if id != "" {
			return one("name", id)
		}
	case "aws_lb_target_group_attachment":
		if validID("aws_lb_target_group", a.TargetGroup) && a.Target != "" && !strings.Contains(a.Target, ",") && s.ownsARN(a.TargetGroup) &&
			(strings.HasPrefix(id, a.TargetGroup+"-") || strings.HasPrefix(id, a.TargetGroup+",")) {
			return one("target", a.TargetGroup, a.Target)
		}
	case "aws_vpc_endpoint_service_allowed_principal":
		rest, legacy := strings.CutPrefix(id, "a-")
		if validID("aws_vpc_endpoint_service", a.Service) && (!legacy || strings.HasPrefix(rest, a.Service)) {
			return one("parent", a.Service)
		}
	case "aws_ecs_task_definition":
		if a.Family != "" && a.Family == id {
			return one("name", a.Family)
		}
	case "aws_ecs_service":
		// The short ARN format omits the cluster but keeps the name.
		prefix := s.arn("ecs") + "service/"
		short, ok := strings.CutPrefix(id, prefix)
		if ok && !conflicts(name, short) && validID(typ, prefix+"cluster/"+short) {
			return one("name", short)
		}
	case "aws_eks_pod_identity_association":
		if associationID.MatchString(id) {
			return one("name", id)
		}
	case "aws_iam_role_policy_attachment", "aws_iam_user_policy_attachment", "aws_iam_group_policy_attachment":
		entity := cmp.Or(a.Role, a.User, a.IAMGroup)
		if pair := entity + "/" + a.Policy; entity != "" && a.Policy != "" && validID(typ, pair) {
			return one("id", identity(typ, pair).id)
		}
	case "aws_ram_principal_association", "aws_ram_resource_association":
		if share, _, _ := strings.Cut(id, ","); validID("aws_ram_resource_share", share) && !conflicts(a.Share, share) && !conflicts(p.Share, share) {
			return one("parent", share)
		}
	case "aws_ec2_transit_gateway_route", "aws_ec2_transit_gateway_route_table_association", "aws_ec2_transit_gateway_route_table_propagation":
		if table, _, _ := strings.Cut(id, "_"); validID("aws_ec2_transit_gateway_route_table", table) && !conflicts(a.Table, table) {
			return one("parent", table)
		}
	case "aws_route53_record":
		if !validID("aws_route53_zone", a.Zone) || !recordType.MatchString(a.Type) || conflicts(p.Zone, a.Zone) || conflicts(p.Type, a.Type) ||
			!strings.HasPrefix(id, a.Zone+"_") {
			return broad
		}
		// An escaped name can have several spellings.
		if fqdn := strings.ToLower(strings.TrimSuffix(a.FQDN, ".")); plainRecord.MatchString(fqdn) {
			return one("record", a.Zone, a.Type, fqdn)
		}
		return one("records", a.Zone, a.Type)
	}
	return broad
}

func (s scope) ownsARN(arn string) bool {
	parts := strings.SplitN(arn, ":", 6)
	return len(parts) == 6 && parts[3] == s.Region && parts[4] == s.Account
}

// queuePath reads the account and queue that every endpoint puts last.
func queuePath(raw string) (account, name string) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" {
		return "", ""
	}
	path := strings.Split(u.Path, "/")
	if len(path) < 3 || !accountPattern.MatchString(path[len(path)-2]) || !queueName.MatchString(path[len(path)-1]) {
		return "", ""
	}
	return path[len(path)-2], path[len(path)-1]
}

// meanings lists every partial that an observed row satisfies.
func meanings(s scope, k key) []partial {
	at := func(components ...string) partial { return partial{s, k.typ, hint(components...)} }
	list := []partial{{s, k.typ, ""}, at("id", k.id)}
	last := k.id[strings.LastIndexByte(k.id, '/')+1:]
	switch k.typ {
	case "aws_sqs_queue":
		list = append(list, partial{scope{Account: s.Account}, k.typ, hint("name", k.id[strings.LastIndexByte(k.id, ':')+1:])})
	case "aws_cloudwatch_event_rule":
		list = append(list, at("name", last))
	case "aws_autoscaling_policy", "aws_autoscaling_schedule":
		_, rest, _ := strings.Cut(k.id, ":autoScalingGroupName/")
		for _, separator := range []string{":policyName/", ":scheduledActionName/"} {
			if group, name, ok := strings.Cut(rest, separator); ok {
				list = append(list, at("name", name), at("group", group, name))
			}
		}
	case "aws_lb_target_group_attachment":
		if part := strings.Split(k.id, ","); len(part) > 1 {
			list = append(list, at("target", part[0], part[1]))
		}
	case "aws_vpc_endpoint_service_allowed_principal", "aws_ram_principal_association", "aws_ram_resource_association":
		list = append(list, at("parent", strings.TrimSuffix(k.id, "/"+last)))
	case "aws_ec2_transit_gateway_route", "aws_ec2_transit_gateway_route_table_association", "aws_ec2_transit_gateway_route_table_propagation":
		table, _, _ := strings.Cut(k.id, "/")
		list = append(list, at("parent", table))
	case "aws_ecs_task_definition":
		family, _, _ := strings.Cut(last, ":")
		list = append(list, at("name", family))
	case "aws_ecs_service":
		list = append(list, at("name", last))
	case "aws_eks_pod_identity_association":
		_, association, _ := strings.Cut(k.id, ",")
		list = append(list, at("name", association))
	case "aws_route53_record":
		if part := strings.Split(k.id, "/"); len(part) > 2 {
			list = append(list, at("records", part[0], part[2]), at("record", part[0], part[2], part[1]))
		}
	}
	return list
}

// mayClaim reports whether an unresolved state object could mean a row.
func (r *Report) mayClaim(typ string) func(s scope, k key) bool {
	for claim := range r.unresolved {
		if claim.typ == typ {
			return func(s scope, k key) bool {
				return slices.ContainsFunc(meanings(s, k), func(p partial) bool { return r.unresolved[p] })
			}
		}
	}
	return func(scope, key) bool { return false }
}

// Concerns reports whether an instance that could not be resolved could mean
// an object that the snapshot scanned for, whether or not it observed one.
func (a Aggregate) Concerns(s inventory.Snapshot) bool {
	return slices.ContainsFunc(a.unresolved, func(p partial) bool {
		return p.Account == s.Account && (p.Region == "" || p.Region == s.Region) &&
			slices.ContainsFunc(s.Collections, func(c inventory.Collection) bool { return c.Type == p.typ })
	})
}
