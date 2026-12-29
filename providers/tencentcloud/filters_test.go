// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
)

// lists records the requests of each action and answers with empty lists.
type lists map[string]map[string]any

func (l lists) RoundTrip(r *http.Request) (*http.Response, error) {
	var request map[string]any
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		return nil, err
	}
	l[r.Header.Get("X-TC-Action")] = request
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"Response": {"RequestId": "1"}}`)), Request: r}, nil
}

// A list request may name IDs only if nothing else that the list leads to can
// be selected. Everything else must read the whole list.
func TestListsAskOnlyForSelectedIDs(t *testing.T) {
	for _, tc := range []struct {
		generator             terraformutils.ServiceGenerator
		action, field, parent string
		child                 string // found only through the parent
	}{
		{&ACLGenerator{}, "DescribeNetworkAcls", "NetworkAclIds", "vpc_acl", "vpc_acl_attachment"},
		{&CbsGenerator{}, "DescribeDisks", "DiskIds", "cbs_storage", "cbs_storage_attachment"},
		{&ClbGenerator{}, "DescribeLoadBalancers", "LoadBalancerIds", "clb_instance", "clb_listener_rule"},
		{&CvmGenerator{}, "DescribeInstances", "InstanceIds", "instance", ""},
		{&EipGenerator{}, "DescribeAddresses", "AddressIds", "eip", "eip_association"},
		{&GaapGenerator{}, "DescribeProxies", "InstanceIds", "gaap_proxy", "gaap_http_rule"},
		{&PtsGenerator{}, "DescribeProjects", "ProjectIds", "pts_project", ""},
		{&RouteTableGenerator{}, "DescribeRouteTables", "RouteTableIds", "route_table", "route_table_entry"},
		{&SecurityGroupGenerator{}, "DescribeSecurityGroups", "SecurityGroupIds", "security_group", "security_group_lite_rule"},
		{&TatGenerator{}, "DescribeCommands", "CommandIds", "tat_command", "tat_invoker"},
		{&VpcGenerator{}, "DescribeVpcs", "VpcIds", "vpc", ""},
	} {
		check := func(want string, filters ...string) {
			t.Helper()
			if got := askedFor(t, tc.generator, tc.action, tc.field, filters...); got != want {
				t.Errorf("%s with %q asks for %q, want %q", tc.action, filters, got, want)
			}
		}
		for _, prefix := range []string{"", "tencentcloud_"} {
			parent := prefix + tc.parent
			check("a b", parent+"=a:b")
			check("a b", parent+"=a", "Type="+parent+";Name=id;Value=b")
			check("a", parent+"=a", "Type="+parent+";Name=name;Value=web")
			check("a", parent+"=a", prefix+"unrelated=x")
			check("", "Type="+parent+";Name=name;Value=web")
			check("", "Name=id;Value=a")
			if tc.child != "" {
				check("", prefix+tc.child+"=x")
				check("", parent+"=a", prefix+tc.child+"=x")
				check("", parent+"=a", "Type="+prefix+tc.child+";Name=name;Value=x")
			}
		}
	}
}

// Both types come from one list, and neither leads to the other.
func TestMySQLReplicasAreSelectedOnTheirOwn(t *testing.T) {
	for _, prefix := range []string{"", "tencentcloud_"} {
		primary, replica := prefix+"mysql_instance=a", prefix+"mysql_readonly_instance=b"
		for _, tc := range []struct {
			want    string
			filters []string
		}{
			{"a b", []string{primary, replica}},
			{"", []string{primary}},
			{"", []string{replica}},
			{"", []string{primary, "Type=" + prefix + "mysql_readonly_instance;Name=name;Value=x"}},
			{"", []string{"Name=id;Value=a"}},
		} {
			if got := askedFor(t, &MysqlGenerator{}, "DescribeDBInstances", "InstanceIds", tc.filters...); got != tc.want {
				t.Errorf("%q asks for %q, want %q", tc.filters, got, tc.want)
			}
		}
	}
}

func askedFor(t *testing.T, g terraformutils.ServiceGenerator, action, field string, filters ...string) string {
	t.Helper()
	requests := lists{}
	defer func(old http.RoundTripper) { http.DefaultTransport = old }(http.DefaultTransport)
	http.DefaultTransport = requests
	g.SetProviderName("tencentcloud")
	g.SetArgs(map[string]any{"region": "ap-guangzhou", "credential": *common.NewCredential("id", "key")})
	if err := g.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	request, ok := requests[action]
	if !ok {
		t.Fatalf("no request %s", action)
	}
	var ids []string
	values, _ := request[field].([]any)
	for _, id := range values {
		ids = append(ids, id.(string))
	}
	slices.Sort(ids)
	return strings.Join(ids, " ")
}
