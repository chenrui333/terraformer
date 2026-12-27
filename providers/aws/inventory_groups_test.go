// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

const (
	groupCache = "arn:aws:elasticache:us-east-1:123456789012:"
	groupRDS   = "arn:aws:rds:us-east-1:123456789012:"
	groupDeny  = `<ErrorResponse><Error><Code>AccessDenied</Code><Message>private-response</Message></Error></ErrorResponse>`
)

var groupLists = map[string]struct{ op, list, member string }{
	"aws_elasticache_subnet_group":    {"DescribeCacheSubnetGroups", "CacheSubnetGroups", "CacheSubnetGroup"},
	"aws_elasticache_parameter_group": {"DescribeCacheParameterGroups", "CacheParameterGroups", "CacheParameterGroup"},
	"aws_db_option_group":             {"DescribeOptionGroups", "OptionGroupsList", "OptionGroup"},
	"aws_rds_cluster_endpoint":        {"DescribeDBClusterEndpoints", "DBClusterEndpoints", "DBClusterEndpointList"},
	"aws_rds_cluster":                 {"DescribeDBClusters", "DBClusters", "DBCluster"},
	"aws_db_instance":                 {"DescribeDBInstances", "DBInstances", "DBInstance"},
	"aws_elasticache_cluster":         {"DescribeCacheClusters", "CacheClusters", "CacheCluster"},
}

// groupPage returns the operation and the response with the given members.
func groupPage(kind, marker string, members ...string) (string, string) {
	l := groupLists[kind]
	var b strings.Builder
	for _, body := range members {
		b.WriteString("<" + l.member + ">" + body + "</" + l.member + ">")
	}
	return l.op, "<" + l.op + "Response><" + l.op + "Result><" + l.list + ">" + b.String() + "</" + l.list + "><Marker>" + marker + "</Marker></" + l.op + "Result></" + l.op + "Response>"
}

func groupScan(t *testing.T, kind string, members ...string) inventory.Collection {
	t.Helper()
	op, body := groupPage(kind, "", members...)
	responses := map[string]string{op: body}
	if kind == "aws_rds_cluster_endpoint" {
		op, body := groupPage("aws_rds_cluster", "",
			`<DBClusterIdentifier>orders</DBClusterIdentifier><Engine>aurora-mysql</Engine><MasterUsername>private-response</MasterUsername>`,
			`<DBClusterIdentifier>paths</DBClusterIdentifier><Engine>neptune</Engine>`)
		responses[op] = body
	}
	return dataScan(t, kind, func(r *http.Request) (*http.Response, error) { return inventoryResponse(t, responses, r) })
}

func groupRow(t *testing.T, c inventory.Collection, id string) inventory.Resource {
	t.Helper()
	i := slices.IndexFunc(c.Resources, func(r inventory.Resource) bool { return r.ID == id })
	if i < 0 {
		t.Fatalf("missing %s: %+v", id, c)
	}
	return c.Resources[i]
}

func TestInventoryGroupFields(t *testing.T) {
	const none = inventory.NotSet
	type fields = map[string]string
	for _, tc := range []struct {
		kind, identity string
		rows           []fieldRow
	}{
		{"aws_elasticache_subnet_group", `<CacheSubnetGroupName>app</CacheSubnetGroupName><ARN>` + groupCache + `subnetgroup:app</ARN><CacheSubnetGroupDescription>private-response</CacheSubnetGroupDescription>`, []fieldRow{
			{`<SupportedNetworkTypes><member>ipv4</member><member>dual_stack</member></SupportedNetworkTypes><Subnets><Subnet><SubnetAvailabilityZone><Name>private-response-a</Name></SubnetAvailabilityZone></Subnet><Subnet><SubnetAvailabilityZone><Name>private-response-b</Name></SubnetAvailabilityZone></Subnet></Subnets>`,
				fields{"supported_network_types": "dual_stack,ipv4", "availability_zone_count": "2"}},
			{`<SupportedNetworkTypes><member>ipv4</member></SupportedNetworkTypes><Subnets><Subnet><SubnetAvailabilityZone><Name>private-response-a</Name></SubnetAvailabilityZone></Subnet></Subnets>`,
				fields{"supported_network_types": "ipv4", "availability_zone_count": "1"}},
			{`<Subnets><Subnet><SubnetIdentifier>subnet-12345678</SubnetIdentifier></Subnet></Subnets>`, fields{"supported_network_types": "", "availability_zone_count": ""}},
		}},
		{"aws_elasticache_parameter_group", `<CacheParameterGroupName>app</CacheParameterGroupName><ARN>` + groupCache + `parametergroup:app</ARN><Description>private-response</Description>`, []fieldRow{
			{`<CacheParameterGroupFamily>redis7</CacheParameterGroupFamily><IsGlobal>true</IsGlobal>`, fields{"family": "redis7", "is_global": "true"}},
			{`<CacheParameterGroupFamily>valkey8</CacheParameterGroupFamily><IsGlobal>false</IsGlobal>`, fields{"family": "valkey8", "is_global": "false"}},
			{"", fields{"family": "", "is_global": ""}},
		}},
		{"aws_db_option_group", `<OptionGroupName>app</OptionGroupName><OptionGroupArn>` + groupRDS + `og:app</OptionGroupArn><OptionGroupDescription>private-response</OptionGroupDescription>`, []fieldRow{
			{`<EngineName>oracle-ee</EngineName><MajorEngineVersion>19</MajorEngineVersion><Options>
<Option><OptionName>Timezone</OptionName><OptionSettings><OptionSetting><Name>TIME_ZONE</Name><Value>private-response</Value></OptionSetting></OptionSettings></Option>
<Option><OptionName>OEM_AGENT</OptionName><OptionDescription>private-response</OptionDescription><OptionVersion>private-response</OptionVersion><OptionSettings><OptionSetting><Name>AGENT_REGISTRATION_PASSWORD</Name><Value>private-response</Value><DefaultValue>private-response</DefaultValue></OptionSetting></OptionSettings></Option></Options>`,
				fields{"engine": "oracle-ee", "major_engine_version": "19", "option_names": "OEM_AGENT,Timezone"}},
			{`<EngineName>mysql</EngineName><MajorEngineVersion>8.0</MajorEngineVersion><Options/>`, fields{"engine": "mysql", "major_engine_version": "8.0", "option_names": none}},
			{"", fields{"engine": "", "major_engine_version": "", "option_names": ""}},
			{`<Options><Option/></Options>`, fields{"option_names": ""}},
		}},
		{"aws_rds_cluster_endpoint", `<DBClusterEndpointIdentifier>report</DBClusterEndpointIdentifier><DBClusterIdentifier>orders</DBClusterIdentifier><DBClusterEndpointArn>` + groupRDS + `cluster-endpoint:report</DBClusterEndpointArn><EndpointType>CUSTOM</EndpointType><Endpoint>private-response</Endpoint>`, []fieldRow{
			{`<CustomEndpointType>READER</CustomEndpointType><Status>available</Status><StaticMembers><member>a</member><member>b</member></StaticMembers><ExcludedMembers/>`,
				fields{"custom_endpoint_type": "READER", "status": "available", "static_member_count": "2", "excluded_member_count": "0"}},
			{`<CustomEndpointType>ANY</CustomEndpointType><Status>modifying</Status><StaticMembers/><ExcludedMembers><member>a</member></ExcludedMembers>`,
				fields{"custom_endpoint_type": "ANY", "status": "modifying", "static_member_count": "0", "excluded_member_count": "1"}},
			{"", fields{"custom_endpoint_type": "", "status": "", "static_member_count": "", "excluded_member_count": ""}},
		}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			checkFieldRows(t, tc.kind, tc.rows, func(body string) inventory.Collection { return groupScan(t, tc.kind, tc.identity+body) })
		})
	}
}

func TestInventoryGroupOwnership(t *testing.T) {
	member := func(tag, name, arn, rest string) string {
		out := "<" + tag + "Name>" + name + "</" + tag + "Name>" + rest
		if arn != "" {
			field := "ARN"
			if tag == "OptionGroup" {
				field = "OptionGroupArn"
			}
			out += "<" + field + ">" + arn + "</" + field + ">"
		}
		return out
	}
	const foreignCache = "arn:aws:elasticache:us-east-1:222222222222:"
	const local, mysql = `<IsGlobal>false</IsGlobal>`, `<EngineName>mysql</EngineName>`
	for _, tc := range []struct {
		kind      string
		members   []string
		ownership map[string]string
	}{
		{"aws_elasticache_subnet_group", []string{
			member("CacheSubnetGroup", "app", groupCache+"subnetgroup:app", ""),
			member("CacheSubnetGroup", "default", groupCache+"subnetgroup:default", `<VpcId>vpc-12345678</VpcId>`),
			member("CacheSubnetGroup", "foreign", foreignCache+"subnetgroup:foreign", ""),
			member("CacheSubnetGroup", "unproven", "", ""),
		}, map[string]string{"app": "account", "default": "external", "foreign": "external", "unproven": "unknown"}},
		{"aws_elasticache_parameter_group", []string{
			member("CacheParameterGroup", "app", groupCache+"parametergroup:app", local),
			member("CacheParameterGroup", "default.redis7", groupCache+"parametergroup:default.redis7", local),
			member("CacheParameterGroup", "default.valkey8", "", local),
			member("CacheParameterGroup", "replicated", groupCache+"parametergroup:replicated", `<IsGlobal>true</IsGlobal>`),
			member("CacheParameterGroup", "unreported", groupCache+"parametergroup:unreported", ""),
		}, map[string]string{"app": "account", "default.redis7": "external", "default.valkey8": "external", "replicated": "unknown", "unreported": "unknown"}},
		{"aws_db_option_group", []string{
			member("OptionGroup", "app", groupRDS+"og:app", mysql),
			member("OptionGroup", "default:mysql-8-0", groupRDS+"og:default:mysql-8-0", mysql),
			member("OptionGroup", "foreign", "arn:aws:rds:us-east-1:222222222222:og:foreign", mysql),
			member("OptionGroup", "unreported", groupRDS+"og:unreported", ""),
		}, map[string]string{"app": "account", "default:mysql-8-0": "external", "foreign": "external", "unreported": "unknown"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := groupScan(t, tc.kind, tc.members...)
			if c.Status != inventory.Complete || len(c.Resources) != len(tc.ownership) {
				t.Fatal(c)
			}
			for id, want := range tc.ownership {
				r := groupRow(t, c, id)
				if r.Ownership != want || (r.OwnerAccount != "") != (id == "foreign") || r.Ownership == "external" && len(r.Links) != 0 {
					t.Errorf("%s: want %s, got %+v", id, want, r)
				}
			}
			// Another object's ARN is not evidence for this name.
			tag := groupLists[tc.kind].member
			c = groupScan(t, tc.kind, strings.Replace(tc.members[0], ":app<", ":other<", 1), member(tag, "kept", "", ""))
			if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].ID != "kept" {
				t.Error(c)
			}
		})
	}
}

func TestInventoryGroupPages(t *testing.T) {
	for kind := range groupLists {
		if extendedReads[kind] == nil || kind == "aws_elasticache_cluster" {
			continue // Existing readers have their own tests.
		}
		for _, mode := range []string{"denied", "later-denied", "malformed", "repeated"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				calls := 0
				c := dataScan(t, kind, func(r *http.Request) (*http.Response, error) {
					calls++
					op, empty := groupPage(kind, "next")
					switch {
					case r.FormValue("Action") != op || calls > 2 || calls == 2 && r.FormValue("Marker") != "next":
						t.Fatal("unexpected query", r.Form)
					case mode == "denied" || mode == "later-denied" && calls == 2:
						return discoveryXML(403, groupDeny)
					case mode == "malformed":
						return discoveryXML(200, "<"+op+"Response><"+op+"Result/></"+op+"Response>")
					}
					return discoveryXML(200, empty)
				})
				want := inventory.Incomplete
				if mode == "denied" {
					want = inventory.Denied
				}
				if c.Status != want || len(c.Resources) != 0 || mode == "denied" && !strings.HasSuffix(c.Permission, ":"+groupLists[kind].op) {
					t.Fatal(c)
				}
			})
		}
	}
}

func groupEndpoint(name, cluster, rest string) string {
	return `<DBClusterEndpointIdentifier>` + name + `</DBClusterEndpointIdentifier><DBClusterIdentifier>` + cluster + `</DBClusterIdentifier><DBClusterEndpointArn>` + groupRDS + `cluster-endpoint:` + name + `</DBClusterEndpointArn><EndpointType>CUSTOM</EndpointType><Status>available</Status>` + rest
}

const (
	groupReader    = `<CustomEndpointType>READER</CustomEndpointType><StaticMembers><member>node-1</member></StaticMembers><ExcludedMembers/>`
	groupAny       = `<CustomEndpointType>ANY</CustomEndpointType><StaticMembers/><ExcludedMembers><member>node-2</member></ExcludedMembers>`
	groupBuiltIn   = `<DBClusterIdentifier>orders</DBClusterIdentifier><Endpoint>private-response</Endpoint><Status>available</Status><EndpointType>READER</EndpointType>`
	groupEndpoints = "aws_rds_cluster_endpoint"
)

func TestInventoryClusterEndpoints(t *testing.T) {
	c := groupScan(t, groupEndpoints, groupBuiltIn, groupEndpoint("report", "orders", groupReader), groupEndpoint("app", "orders", groupAny),
		groupEndpoint("graph", "paths", groupReader), groupEndpoint("primary", "orders", `<CustomEndpointType>WRITER</CustomEndpointType>`))
	if c.Status != inventory.Complete || len(c.Resources) != 4 {
		t.Fatal(c)
	}
	cluster := inventory.Link{Relation: "cluster", Type: "aws_rds_cluster", ID: "orders"}
	for id, want := range map[string]struct {
		ownership string
		links     []inventory.Link
	}{
		"report": {"account", []inventory.Link{cluster, {Relation: "static-member", Type: "aws_rds_cluster_instance", ID: "node-1"}}},
		"app":    {"account", []inventory.Link{cluster, {Relation: "excluded-member", Type: "aws_rds_cluster_instance", ID: "node-2"}}},
		// Neptune shares the API but has its own Terraform resource.
		"graph": {"external", nil},
		// The provider accepts only READER and ANY.
		"primary": {"unknown", []inventory.Link{cluster}},
	} {
		if r := groupRow(t, c, id); r.Ownership != want.ownership || !slices.Equal(r.Links, want.links) {
			t.Errorf("%s: want %+v, got %+v", id, want, r)
		}
	}
}

// An endpoint does not name its engine. If its cluster cannot be read, the
// endpoint stays visible but nothing shows that it belongs to Aurora.
func TestInventoryClusterEndpointParents(t *testing.T) {
	for _, mode := range []string{"denied", "later-denied", "missing", "no-custom"} {
		t.Run(mode, func(t *testing.T) {
			clusters := 0
			c := dataScan(t, groupEndpoints, func(r *http.Request) (*http.Response, error) {
				if op, _ := groupPage(groupEndpoints, ""); r.FormValue("Action") == op {
					members := []string{groupBuiltIn}
					if mode != "no-custom" {
						members = append(members, groupEndpoint("report", "orders", groupReader), groupEndpoint("late", "billing", groupReader))
					}
					_, body := groupPage(groupEndpoints, "", members...)
					return discoveryXML(200, body)
				}
				clusters++
				if mode == "denied" || clusters == 2 {
					return discoveryXML(403, groupDeny)
				}
				marker := ""
				if mode == "later-denied" {
					marker = "next"
				}
				_, body := groupPage("aws_rds_cluster", marker, `<DBClusterIdentifier>orders</DBClusterIdentifier><Engine>aurora-postgresql</Engine>`)
				return discoveryXML(200, body)
			})
			if mode == "no-custom" {
				if c.Status != inventory.Complete || len(c.Resources) != 0 || clusters != 0 {
					t.Fatal(c, clusters)
				}
				return
			}
			if c.Status != inventory.Incomplete || c.Permission != "" || len(c.Resources) != 2 {
				t.Fatal(c)
			}
			want := "account"
			if mode == "denied" {
				want = "unknown"
			}
			late := groupRow(t, c, "late")
			if groupRow(t, c, "report").Ownership != want || late.Ownership != "unknown" || !slices.Contains(late.Evidence, "engine-unverified") || len(late.Links) != 1 {
				t.Fatal(c)
			}
		})
	}
}

// Databases and caches already named these groups. Without a group scan the
// graph cannot resolve them.
func TestInventoryGroupLinksResolve(t *testing.T) {
	const instance = `<DBInstanceIdentifier>app</DBInstanceIdentifier><DBInstanceArn>` + groupRDS + `db:app</DBInstanceArn><DbiResourceId>db-ABCDEFGHIJKLMNOPQRSTUVWXYZ</DbiResourceId><Engine>mysql</Engine><DBInstanceStatus>available</DBInstanceStatus>
<OptionGroupMemberships><OptionGroupMembership><OptionGroupName>default:mysql-8-0</OptionGroupName></OptionGroupMembership><OptionGroupMembership><OptionGroupName>app-mysql</OptionGroupName></OptionGroupMembership></OptionGroupMemberships>`
	members := map[string][]string{
		"aws_db_instance": {instance},
		"aws_rds_cluster": {`<DBClusterIdentifier>orders</DBClusterIdentifier><DBClusterArn>` + groupRDS + `cluster:orders</DBClusterArn><Engine>aurora-mysql</Engine><Status>available</Status>
<DBClusterOptionGroupMemberships><DBClusterOptionGroup><DBClusterOptionGroupName>default:aurora-mysql-8-0</DBClusterOptionGroupName></DBClusterOptionGroup></DBClusterOptionGroupMemberships>`},
		"aws_elasticache_cluster": {`<CacheClusterId>cart</CacheClusterId><ARN>` + groupCache + `cluster:cart</ARN><Engine>redis</Engine><CacheClusterStatus>available</CacheClusterStatus><CacheSubnetGroupName>cart-private</CacheSubnetGroupName>`},
		"aws_elasticache_subnet_group": {`<CacheSubnetGroupName>cart-private</CacheSubnetGroupName><ARN>` + groupCache + `subnetgroup:cart-private</ARN><VpcId>vpc-12345678</VpcId>
<Subnets><Subnet><SubnetIdentifier>subnet-12345678</SubnetIdentifier></Subnet></Subnets>`},
		"aws_db_option_group": {
			`<OptionGroupName>default:mysql-8-0</OptionGroupName><OptionGroupArn>` + groupRDS + `og:default:mysql-8-0</OptionGroupArn><EngineName>mysql</EngineName><Options/>`,
			`<OptionGroupName>default:aurora-mysql-8-0</OptionGroupName><OptionGroupArn>` + groupRDS + `og:default:aurora-mysql-8-0</OptionGroupArn><EngineName>aurora-mysql</EngineName><Options/>`,
			`<OptionGroupName>app-mysql</OptionGroupName><OptionGroupArn>` + groupRDS + `og:app-mysql</OptionGroupArn><EngineName>mysql</EngineName><VpcId>vpc-12345678</VpcId>
<Options><Option><OptionName>MEMCACHED</OptionName><VpcSecurityGroupMemberships><VpcSecurityGroupMembership><VpcSecurityGroupId>sg-12345678</VpcSecurityGroupId></VpcSecurityGroupMembership></VpcSecurityGroupMemberships></Option></Options>`,
		},
	}
	responses := map[string]string{}
	for kind, bodies := range members {
		op, body := groupPage(kind, "", bodies...)
		responses[op] = body
	}
	nodes := func(kinds ...string) map[string]relationships.Node {
		t.Helper()
		cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
			if strings.HasPrefix(r.URL.Host, "sts.") {
				return discoveryXML(200, inventoryIdentity)
			}
			return inventoryResponse(t, responses, r)
		})
		s, err := scanInventory(t.Context(), cfg, cfg.Region, kinds)
		if err != nil {
			t.Fatal(err)
		}
		report, err := relationships.Build([]inventory.Snapshot{s}, nil, "", false)
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]relationships.Node{}
		for _, n := range report.Nodes.All() {
			found[strings.TrimPrefix(n.Key, "aws/123456789012/us-east-1/")] = n
		}
		return found
	}
	consumers := []string{"aws_db_instance", "aws_rds_cluster", "aws_elasticache_cluster"}
	before := nodes(consumers...)
	after := nodes(append(consumers, "aws_db_option_group", "aws_elasticache_subnet_group")...)
	for key, ownership := range map[string]string{
		"aws_db_option_group/app-mysql":                  "account",
		"aws_db_option_group/default%3Amysql-8-0":        "external",
		"aws_db_option_group/default%3Aaurora-mysql-8-0": "external",
		"aws_elasticache_subnet_group/cart-private":      "account",
	} {
		if n, ok := before[key]; !ok || !n.Unresolved || n.Dependents != 1 {
			t.Errorf("%s: expected an unresolved link without a group scan, got %+v", key, n)
		}
		if n, ok := after[key]; !ok || n.Unresolved || n.Dependents != 1 || n.Ownership != ownership {
			t.Errorf("%s: link does not resolve: %+v", key, n)
		}
	}
	// The groups extend the graph to the network that they need.
	for _, key := range []string{"aws_vpc/vpc-12345678", "aws_subnet/subnet-12345678", "aws_security_group/sg-12345678"} {
		if _, ok := after[key]; !ok {
			t.Errorf("missing network dependency %s in %v", key, after)
		}
	}
}

// The scan helper rejects marked values. Also check the raw snapshot for the
// names of secret settings.
func TestInventoryOptionSettingsStayOut(t *testing.T) {
	c := groupScan(t, "aws_db_option_group", `<OptionGroupName>app</OptionGroupName><OptionGroupArn>`+groupRDS+`og:app</OptionGroupArn><EngineName>oracle-ee</EngineName>
<Options><Option><OptionName>OEM_AGENT</OptionName><Port>3872</Port><OptionSettings><OptionSetting><Name>AGENT_REGISTRATION_PASSWORD</Name><Value>private-response</Value></OptionSetting></OptionSettings></Option></Options>`)
	data, err := json.Marshal(c)
	if err != nil || !strings.Contains(string(data), "OEM_AGENT") {
		t.Fatalf("missing option: %s, %v", data, err)
	}
	for _, leaked := range []string{"private-response", "AGENT_REGISTRATION_PASSWORD", "3872"} {
		if strings.Contains(string(data), leaked) {
			t.Errorf("copied option setting %s: %s", leaked, data)
		}
	}
}
