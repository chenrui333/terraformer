// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
)

// account answers from an account with two or three objects in every list and
// records what was read. Like the API, it obeys the IDs in a request.
type account struct{ reads []string }

func (a *account) RoundTrip(r *http.Request) (*http.Response, error) {
	var request map[string]any
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		return nil, err
	}
	action := r.Header.Get("X-TC-Action")
	text := func(key string) string { value, _ := request[key].(string); return value }
	list := func(set, idsField, idField string, objects ...string) string {
		ids, limited := request[idsField].([]any)
		var found []string
		for _, object := range objects {
			var fields map[string]any
			if err := json.Unmarshal([]byte(object), &fields); err != nil {
				panic(err)
			}
			if !limited || slices.Contains(ids, fields[idField]) {
				found = append(found, object)
			}
		}
		if limited {
			action += fmt.Sprint(ids)
		}
		return fmt.Sprintf(`"%s": [%s]`, set, strings.Join(found, ","))
	}
	var body string
	switch action {
	case "DescribeNetworkAcls":
		body = list("NetworkAclSet", "NetworkAclIds", "NetworkAclId",
			`{"NetworkAclId": "a", "NetworkAclName": "", "SubnetSet": [{"SubnetId": "s"}, {"SubnetId": "t"}]}`,
			`{"NetworkAclId": "b", "NetworkAclName": "", "SubnetSet": [{"SubnetId": "u"}]}`)
	case "DescribeDisks":
		body = list("DiskSet", "DiskIds", "DiskId", `{"DiskId": "a", "Attached": true}`, `{"DiskId": "b", "Attached": true}`)
	case "DescribeLoadBalancers":
		body = list("LoadBalancerSet", "LoadBalancerIds", "LoadBalancerId",
			`{"LoadBalancerId": "a", "LoadBalancerName": ""}`, `{"LoadBalancerId": "b", "LoadBalancerName": ""}`, `{"LoadBalancerId": "c", "LoadBalancerName": ""}`)
	case "DescribeTargets":
		action += " " + text("LoadBalancerId")
		body = `"Listeners": [{"ListenerId": "l", "Targets": [{}], "Rules": []}, {"ListenerId": "m", "Rules": [{"LocationId": "r", "Targets": [{}]}]}]`
	case "DescribeInstances":
		body = list("InstanceSet", "InstanceIds", "InstanceId", `{"InstanceId": "a", "InstanceName": ""}`, `{"InstanceId": "b", "InstanceName": ""}`)
	case "DescribeAddresses":
		body = list("AddressSet", "AddressIds", "AddressId", `{"AddressId": "a", "InstanceId": "i"}`, `{"AddressId": "b", "InstanceId": "j"}`)
	case "DescribeProxies":
		body = list("ProxySet", "InstanceIds", "ProxyId", `{"ProxyId": "a", "ProxyName": ""}`, `{"ProxyId": "b", "ProxyName": ""}`)
	case "DescribeRealServers":
		body = `"RealServerSet": [{"RealServerId": "s", "RealServerName": ""}]`
	case "DescribeHTTPListeners", "DescribeTCPListeners":
		action += " " + text("ProxyId")
		body = fmt.Sprintf(`"ListenerSet": [{"ListenerId": "%s-%s", "ListenerName": ""}]`, strings.ToLower(action[8:9]), text("ProxyId"))
	case "DescribeHTTPSListeners", "DescribeUDPListeners":
		action += " " + text("ProxyId")
	case "DescribeRules":
		action += " " + text("ListenerId")
		body = fmt.Sprintf(`"DomainRuleSet": [{"Domain": "d", "RuleSet": [{"RuleId": "rule-%s"}]}]`, text("ListenerId"))
	case "DescribeProjects":
		body = list("ProjectSet", "ProjectIds", "ProjectId", `{"ProjectId": "a"}`, `{"ProjectId": "b"}`)
	case "DescribeRouteTables":
		body = list("RouteTableSet", "RouteTableIds", "RouteTableId",
			`{"RouteTableId": "a", "RouteTableName": "", "RouteSet": [{"RouteId": 1}, {"RouteId": 2}]}`, `{"RouteTableId": "b", "RouteTableName": "", "RouteSet": [{"RouteId": 3}]}`)
	case "DescribeSecurityGroups":
		body = list("SecurityGroupSet", "SecurityGroupIds", "SecurityGroupId", `{"SecurityGroupId": "a", "SecurityGroupName": ""}`, `{"SecurityGroupId": "b", "SecurityGroupName": ""}`)
	case "DescribeCommands":
		body = list("CommandSet", "CommandIds", "CommandId", `{"CommandId": "a"}`, `{"CommandId": "b"}`)
	case "DescribeInvokers":
		filter := request["Filters"].([]any)[0].(map[string]any)
		command := filter["Values"].([]any)[0].(string)
		action += " " + command
		body = fmt.Sprintf(`"InvokerSet": [{"InvokerId": "i-%s"}]`, command)
	case "DescribeVpcs":
		body = list("VpcSet", "VpcIds", "VpcId", `{"VpcId": "a", "VpcName": ""}`, `{"VpcId": "b", "VpcName": ""}`)
	case "DescribeDBInstances":
		body = list("Items", "InstanceIds", "InstanceId",
			`{"InstanceId": "a", "InstanceName": "", "InstanceType": 1}`, `{"InstanceId": "b", "InstanceName": "", "InstanceType": 3}`, `{"InstanceId": "c", "InstanceName": "", "InstanceType": 1}`)
	}
	a.reads = append(a.reads, strings.TrimPrefix(action, "Describe"))
	if body != "" {
		body += ","
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"Response": {` + body + `"RequestId": "1"}}`)), Request: r}, nil
}

// An ID filter decides which objects are found, and which lists are read.
func TestFiltersDecideWhatIsReadAndFound(t *testing.T) {
	const (
		someBalancer = "Type=clb_instance;Name=name;Value=web"
		noProxy      = "gaap_proxy=none"
	)
	for _, tc := range []struct {
		generator    terraformutils.ServiceGenerator
		filters      string // separated by a space
		found, reads string
	}{
		// Repeated filters intersect, also with those for all types.
		{&VpcGenerator{}, "", "vpc=a vpc=b", "Vpcs"},
		{&VpcGenerator{}, "vpc=a", "vpc=a", "Vpcs[a]"},
		{&VpcGenerator{}, "vpc=a:b vpc=b:c", "vpc=b", "Vpcs[b]"},
		{&VpcGenerator{}, "vpc=a vpc=b", "", ""},
		{&VpcGenerator{}, "vpc=a:b Name=id;Value=b:c", "vpc=b", "Vpcs[b]"},
		{&VpcGenerator{}, "Name=id;Value=b", "vpc=b", "Vpcs"},
		{&VpcGenerator{}, "Type=vpc;Name=name;Value=web", "vpc=a vpc=b", "Vpcs"},
		{&VpcGenerator{}, "unrelated=x", "vpc=a vpc=b", "Vpcs"},
		{&CvmGenerator{}, "instance=a", "instance=a", "Instances[a]"},
		{&PtsGenerator{}, "pts_project=a", "pts_project=a", "Projects[a]"},

		// The children of a selected parent come with it. A child with a filter
		// of its own comes from any parent, which stays out.
		{&ACLGenerator{}, "vpc_acl=a", "vpc_acl=a vpc_acl_attachment=a#s vpc_acl_attachment=a#t", "NetworkAcls[a]"},
		{&ACLGenerator{}, "vpc_acl_attachment=b#u", "vpc_acl=a vpc_acl=b vpc_acl_attachment=b#u", "NetworkAcls"},
		{&ACLGenerator{}, "vpc_acl=a vpc_acl_attachment=b#u", "vpc_acl=a vpc_acl_attachment=b#u", "NetworkAcls"},
		{&CbsGenerator{}, "cbs_storage=a", "cbs_storage=a cbs_storage_attachment=a", "Disks[a]"},
		{&CbsGenerator{}, "cbs_storage=a cbs_storage_attachment=b", "cbs_storage=a cbs_storage_attachment=b", "Disks"},
		{&EipGenerator{}, "eip=a", "eip=a eip_association=a::i", "Addresses[a]"},
		{&EipGenerator{}, "eip=a eip_association='b::j'", "eip=a eip_association=b::j", "Addresses"},
		{&RouteTableGenerator{}, "route_table=a", "route_table=a route_table_entry=1.a route_table_entry=2.a", "RouteTables[a]"},
		{&RouteTableGenerator{}, "route_table=a route_table_entry=3.b", "route_table=a route_table_entry=3.b", "RouteTables"},
		{&SecurityGroupGenerator{}, "security_group=a", "security_group=a security_group_lite_rule=a", "SecurityGroups[a]"},
		{&SecurityGroupGenerator{}, "security_group=a security_group_lite_rule=b", "security_group=a security_group_lite_rule=b", "SecurityGroups"},
		{&TatGenerator{}, "tat_command=a", "tat_command=a tat_invoker=i-a", "Commands[a] Invokers a"},
		{&TatGenerator{}, "tat_command=a tat_invoker=i-b", "tat_command=a tat_invoker=i-b", "Commands Invokers a Invokers b"},

		// The ID of a child says which parents matter.
		{&ClbGenerator{}, "clb_instance=c", "clb_attachment=#l#c clb_attachment=r#m#c clb_instance=c clb_listener=c#l clb_listener=c#m clb_listener_rule=c#m#r", "LoadBalancers[c] Targets c"},
		{&ClbGenerator{}, "clb_instance=a clb_listener=b#l", "clb_attachment=#l#b clb_instance=a clb_listener=b#l", "LoadBalancers Targets b"},
		{&ClbGenerator{}, "clb_instance=a clb_listener=b#l clb_listener_rule=c#m#r", "clb_attachment=#l#b clb_attachment=r#m#c clb_instance=a clb_listener=b#l clb_listener_rule=c#m#r", "LoadBalancers Targets b Targets c"},
		{&ClbGenerator{}, "clb_instance=a clb_attachment=r#m#b", "clb_attachment=r#m#b clb_instance=a clb_listener=a#l clb_listener=a#m clb_listener_rule=a#m#r", "LoadBalancers Targets a Targets b"},
		{&ClbGenerator{}, "Name=id;Value=b#m", "clb_listener=b#m", "LoadBalancers Targets b"},
		{&ClbGenerator{}, someBalancer + " clb_listener=b#l", "clb_attachment=#l#b clb_instance=a clb_instance=b clb_instance=c clb_listener=b#l", "LoadBalancers Targets b"},

		{&GaapGenerator{}, "gaap_proxy=a gaap_realserver=none",
			"gaap_http_domain=h-a+HTTP+d gaap_http_rule=rule-h-a gaap_layer4_listener=t-a gaap_layer7_listener=h-a gaap_proxy=a",
			"Certificates HTTPListeners a HTTPSListeners a Proxies[a] RealServers Rules h-a TCPListeners a UDPListeners a"},
		{&GaapGenerator{}, "gaap_proxy=a gaap_layer4_listener=t-b gaap_layer7_listener=none",
			"gaap_layer4_listener=t-b gaap_proxy=a gaap_realserver=s",
			"Certificates HTTPListeners a HTTPListeners b HTTPSListeners a HTTPSListeners b Proxies RealServers TCPListeners a TCPListeners b UDPListeners a UDPListeners b"},
		{&GaapGenerator{}, noProxy + " gaap_http_domain=h-b+HTTP+d",
			"gaap_http_domain=h-b+HTTP+d gaap_http_rule=rule-h-b gaap_realserver=s",
			"Certificates HTTPListeners a HTTPListeners b HTTPSListeners a HTTPSListeners b Proxies RealServers Rules h-b"},

		// One list has both types, and neither leads to the other.
		{&MysqlGenerator{}, "mysql_instance=a mysql_readonly_instance=b", "mysql_instance=a mysql_readonly_instance=b", "DBInstances[a b]"},
		{&MysqlGenerator{}, "mysql_instance=a", "mysql_instance=a mysql_readonly_instance=b", "DBInstances"},
		{&MysqlGenerator{}, "mysql_readonly_instance=b", "mysql_instance=a mysql_instance=c mysql_readonly_instance=b", "DBInstances"},
		{&MysqlGenerator{}, "mysql_instance=a mysql_instance=c mysql_readonly_instance=b", "mysql_readonly_instance=b", "DBInstances[b]"},
		{&MysqlGenerator{}, "mysql_instance=a mysql_instance=c mysql_readonly_instance=a mysql_readonly_instance=b", "", ""},
	} {
		found, reads := discover(t, tc.generator, strings.Fields(tc.filters))
		if found != tc.found {
			t.Errorf("%T with %q found\n%s, want\n%s", tc.generator, tc.filters, found, tc.found)
		}
		if reads != tc.reads {
			t.Errorf("%T with %q read\n%s, want\n%s", tc.generator, tc.filters, reads, tc.reads)
		}
	}
}

func discover(t *testing.T, g terraformutils.ServiceGenerator, filters []string) (found, reads string) {
	t.Helper()
	server := &account{}
	defer func(old http.RoundTripper) { http.DefaultTransport = old }(http.DefaultTransport)
	http.DefaultTransport = server
	g.SetProviderName("tencentcloud")
	g.SetArgs(map[string]any{"region": "ap-guangzhou", "credential": *common.NewCredential("id", "key")})
	if err := g.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatalf("%q: %v", filters, err)
	}
	var ids []string
	for _, r := range g.GetResources() {
		ids = append(ids, strings.TrimPrefix(r.InstanceInfo.Type, "tencentcloud_")+"="+r.InstanceState.ID)
	}
	g.SetResources(nil)
	slices.Sort(ids)
	slices.Sort(server.reads)
	return strings.Join(ids, " "), strings.Join(server.reads, " ")
}
