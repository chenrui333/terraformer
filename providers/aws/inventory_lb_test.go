// SPDX-License-Identifier: Apache-2.0
//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const (
	testELBPrefix    = "arn:aws:elasticloadbalancing:us-east-1:123456789012:"
	testELBPath      = "app/k8s-demo/0123456789abcdef"
	testELB          = testELBPrefix + "loadbalancer/" + testELBPath
	testELBListener  = testELBPrefix + "listener/" + testELBPath + "/1111111111111111"
	testELBRule      = testELBPrefix + "listener-rule/" + testELBPath + "/1111111111111111/2222222222222222"
	testELBGroup     = testELBPrefix + "targetgroup/demo/3333333333333333"
	testELBCert      = "arn:aws:acm:us-east-1:123456789012:certificate/11111111-2222-3333-4444-555555555555"
	testELBSNI       = "arn:aws:iam::123456789012:server-certificate/site"
	testELBLBs       = `<LoadBalancers><member><Type>application</Type><LoadBalancerName>k8s-demo</LoadBalancerName><LoadBalancerArn>` + testELB + `</LoadBalancerArn><VpcId>vpc-12345678</VpcId><AvailabilityZones><member><SubnetId>subnet-12345678</SubnetId></member></AvailabilityZones></member></LoadBalancers>`
	testELBActions   = `<member><Type>authenticate-oidc</Type><AuthenticateOidcConfig><ClientSecret>private-value</ClientSecret></AuthenticateOidcConfig></member><member><Type>forward</Type><ForwardConfig><TargetGroups><member><TargetGroupArn>` + testELBGroup + `</TargetGroupArn></member></TargetGroups></ForwardConfig></member>`
	testELBListeners = `<Listeners><member><LoadBalancerArn>` + testELB + `</LoadBalancerArn><ListenerArn>` + testELBListener + `</ListenerArn><Protocol>HTTPS</Protocol><Port>443</Port><Certificates><member><CertificateArn>` + testELBCert + `</CertificateArn></member></Certificates><DefaultActions>` + testELBActions + `</DefaultActions></member></Listeners>`
	testELBGroups    = `<TargetGroups><member><TargetGroupArn>` + testELBGroup + `</TargetGroupArn><TargetType>ip</TargetType><Protocol>HTTP</Protocol><Port>80</Port><HealthCheckPath>/ready?token=private-value</HealthCheckPath></member></TargetGroups>`
)

func scanTestELB(t *testing.T, kind string, respond func(string, url.Values) string) inventory.Collection {
	t.Helper()
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		action := r.Form.Get("Action")
		data := respond(action, r.Form)
		if data == "denied" {
			return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>private-value</Message></Error></ErrorResponse>`)
		}
		if data == "" {
			t.Fatalf("unexpected call %s", action)
		}
		return discoveryXML(200, "<"+action+"Response><"+action+"Result>"+data+"</"+action+"Result></"+action+"Response>")
	})
	s, err := scanInventory(t.Context(), cfg, cfg.Region, []string{kind})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), "private-value") {
		t.Fatal("unsafe inventory output")
	}
	c := s.Collections[0]
	spec, ok := inventory.Lookup(kind)
	if !ok || spec.ImportByID {
		t.Fatal("controller-managed resources must not be suggested for automatic adoption")
	}
	for _, r := range c.Resources {
		if spec.StateID != nil && !spec.StateID.MatchString(r.ID) {
			t.Fatalf("invalid identity %s", r.ID)
		}
		for k := range r.Config {
			if !slices.Contains(spec.Fields, k) {
				t.Fatalf("unregistered field %s", k)
			}
		}
	}
	return c
}

func testELBTags(id, tags string) string {
	return `<TagDescriptions><member><ResourceArn>` + id + `</ResourceArn><Tags>` + tags + `</Tags></member></TagDescriptions>`
}

func TestInventoryLBStateAndNetworkScope(t *testing.T) {
	for _, tc := range []struct {
		kind, state, owner string
		links              int
	}{
		{"aws_lb", "active", "account", 3},
		{"aws_lb", "active_impaired", "account", 3},
		{"aws_lb", "provisioning", "unknown", 3},
		{"aws_lb", "failed", "unknown", 3},
		{"aws_lb_target_group", "", "account", 1},
	} {
		t.Run(tc.kind+tc.state, func(t *testing.T) {
			c := scanTestELB(t, tc.kind, func(action string, v url.Values) string {
				switch action {
				case "DescribeLoadBalancers":
					return strings.Replace(testELBLBs, "</member></LoadBalancers>", `<State><Code>`+tc.state+`</Code><Reason>private-value</Reason></State><SecurityGroups><member>sg-12345678</member></SecurityGroups></member></LoadBalancers>`, 1)
				case "DescribeTargetGroups":
					return strings.Replace(testELBGroups, "</member>", `<VpcId>vpc-12345678</VpcId></member>`, 1)
				case "DescribeTags":
					return testELBTags(v.Get("ResourceArns.member.1"), "")
				}
				return ""
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
			r := c.Resources[0]
			if r.Config["state"] != tc.state || r.Ownership != tc.owner || len(r.Links) != tc.links {
				t.Fatal(r)
			}
			for _, l := range r.Links {
				if !l.Inferred || l.Account != "" {
					t.Fatalf("asserted ownership of shared network dependency: %+v", l)
				}
			}
		})
	}
}

func TestInventoryLBConflictingScope(t *testing.T) {
	for _, body := range []string{
		strings.Replace(testELBLBs, "arn:aws:", "arn:aws-cn:", 1),
		strings.Replace(testELBLBs, "app/", "net/", 1),
	} {
		c := scanTestELB(t, "aws_lb", func(action string, v url.Values) string {
			switch action {
			case "DescribeLoadBalancers":
				return body
			case "DescribeTags":
				return testELBTags(v.Get("ResourceArns.member.1"), "")
			}
			return ""
		})
		if c.Status != inventory.Incomplete || len(c.Resources) != 0 {
			t.Error(c)
		}
	}
}

func TestInventoryLBRejectNetworkTarget(t *testing.T) {
	c := scanTestELB(t, "aws_lb_target_group_attachment", func(action string, _ url.Values) string {
		switch action {
		case "DescribeTargetGroups":
			return strings.Replace(testELBGroups, ">ip<", ">alb<", 1)
		case "DescribeTags":
			return testELBTags(testELBGroup, "")
		case "DescribeTargetHealth":
			return `<TargetHealthDescriptions><member><Target><Id>` + strings.Replace(testELB, "app/", "net/", 1) + `</Id></Target></member></TargetHealthDescriptions>`
		}
		return ""
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 0 {
		t.Fatal(c)
	}
}

func TestInventoryLBScopedHealthDenial(t *testing.T) {
	second := strings.Replace(testELBGroup, "/demo/", "/allowed/", 1)
	c := scanTestELB(t, "aws_lb_target_group_attachment", func(action string, v url.Values) string {
		switch action {
		case "DescribeTargetGroups":
			if v.Get("Marker") == "" {
				return testELBGroups + "<NextMarker>more</NextMarker>"
			}
			return strings.Replace(testELBGroups, testELBGroup, second, 1)
		case "DescribeTags":
			return testELBTags(v.Get("ResourceArns.member.1"), "")
		case "DescribeTargetHealth":
			if v.Get("TargetGroupArn") == testELBGroup {
				return "denied"
			}
			return `<TargetHealthDescriptions><member><Target><Id>10.0.0.1</Id><Port>80</Port></Target></member></TargetHealthDescriptions>`
		}
		return ""
	})
	if c.Status != inventory.Incomplete || c.Permission != "" || len(c.Resources) != 1 || c.Resources[0].ID != second+",10.0.0.1,80" {
		t.Fatal(c)
	}
}

func TestInventoryLBDrainingTarget(t *testing.T) {
	c := scanTestELB(t, "aws_lb_target_group_attachment", func(action string, _ url.Values) string {
		switch action {
		case "DescribeTargetGroups":
			return strings.Replace(testELBGroups, ">ip<", ">instance<", 1)
		case "DescribeTags":
			return testELBTags(testELBGroup, "")
		case "DescribeTargetHealth":
			return `<TargetHealthDescriptions>
		<member><Target><Id>i-12345678</Id><Port>80</Port></Target><TargetHealth><State>healthy</State></TargetHealth></member>
		<member><Target><Id>i-87654321</Id><Port>80</Port></Target><TargetHealth><State>draining</State><Reason>Target.DeregistrationInProgress</Reason></TargetHealth></member>
		</TargetHealthDescriptions>`
		}
		return ""
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != testELBGroup+",i-12345678,80" || !slices.Contains(c.Resources[0].Links, inventory.Link{Type: "aws_instance", ID: "i-12345678", Relation: "target", Inferred: true}) {
		t.Fatal(c)
	}
}

func TestInventoryLBIncompleteChildren(t *testing.T) {
	for _, tc := range []struct{ kind, mode string }{
		{"aws_lb", "tags-denied"},
		{"aws_lb", "gateway"},
		{"aws_lb_target_group_attachment", "health-denied"},
		{"aws_lb_listener_rule", "rules-later-denied"},
		{"aws_lb_listener_certificate", "certificates-later-denied"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			c := scanTestELB(t, tc.kind, func(action string, v url.Values) string {
				switch action {
				case "DescribeLoadBalancers":
					if tc.mode == "gateway" {
						return strings.NewReplacer("application", "gateway", "app/", "gwy/").Replace(testELBLBs)
					}
					return testELBLBs
				case "DescribeTargetGroups":
					return testELBGroups
				case "DescribeTags":
					if tc.mode == "tags-denied" {
						return "denied"
					}
					return testELBTags(v.Get("ResourceArns.member.1"), "")
				case "DescribeTargetHealth":
					return "denied"
				case "DescribeListeners":
					return testELBListeners
				case "DescribeRules", "DescribeListenerCertificates":
					if v.Get("Marker") == "more" {
						return "denied"
					}
					if action == "DescribeRules" {
						return `<Rules/><NextMarker>more</NextMarker>`
					}
					return `<Certificates><member><IsDefault>true</IsDefault><CertificateArn>` + testELBCert + `</CertificateArn></member></Certificates><NextMarker>more</NextMarker>`
				}
				return ""
			})
			if c.Status != inventory.Incomplete {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryLBTargets(t *testing.T) {
	for _, tc := range []struct{ value, owner string }{{"owned", "external"}, {"shared", "unknown"}} {
		t.Run(tc.value, func(t *testing.T) {
			c := scanTestELB(t, "aws_lb_target_group_attachment", func(action string, v url.Values) string {
				switch action {
				case "DescribeTargetGroups":
					return testELBGroups
				case "DescribeTags":
					return testELBTags(testELBGroup, `<member><Key>kubernetes.io/cluster/private-value</Key><Value>`+tc.value+`</Value></member>`)
				case "DescribeTargetHealth":
					if v.Get("TargetGroupArn") != testELBGroup {
						t.Fatal("wrong group")
					}
					return `<TargetHealthDescriptions><member><Target><Id>10.0.0.1</Id><Port>81</Port><AvailabilityZone>all</AvailabilityZone></Target></member><member><Target><Id>10.0.0.1</Id><Port>80</Port><AvailabilityZone>all</AvailabilityZone></Target></member></TargetHealthDescriptions>`
				}
				return ""
			})
			if c.Status != "complete" || len(c.Resources) != 2 {
				t.Fatal(c)
			}
			r := c.Resources[0]
			if r.ID != testELBGroup+",10.0.0.1,80,all" || r.Ownership != tc.owner || !slices.Contains(r.Links, inventory.Link{Type: "aws_lb_target_group", ID: testELBGroup, Relation: "registered-with"}) || slices.Contains(r.Evidence, "kubernetes-target-group") != (tc.owner == "external") {
				t.Fatal(r)
			}
		})
	}
}

func TestInventoryLBProjection(t *testing.T) {
	for _, tc := range []struct{ kind, id, dep, relation string }{
		{"aws_lb", testELB, "subnet-12345678", "subnet"},
		{"aws_lb_target_group", testELBGroup, "", ""},
		{"aws_lb_listener", testELBListener, testELBCert, "default-certificate"},
		{"aws_lb_listener_rule", testELBRule, testELBGroup, "forwards-to"},
		{"aws_lb_listener_certificate", testELBListener + "_" + testELBSNI, testELBSNI, "certificate"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := scanTestELB(t, tc.kind, func(action string, v url.Values) string {
				switch action {
				case "DescribeTags":
					return testELBTags(v.Get("ResourceArns.member.1"), `<member><Key>other</Key><Value>private-value</Value></member>`)
				case "DescribeLoadBalancers":
					if v.Get("Marker") == "" {
						return `<LoadBalancers/><NextMarker>next</NextMarker>`
					}
					if v.Get("Marker") == "next" {
						return testELBLBs
					}
				case "DescribeListeners":
					if v.Get("LoadBalancerArn") == testELB {
						return testELBListeners
					}
				case "DescribeTargetGroups":
					return testELBGroups
				case "DescribeRules":
					if tc.kind == "aws_lb_listener_rule" && v.Get("ListenerArn") == testELBListener {
						return `<Rules><member><IsDefault>true</IsDefault><RuleArn>` + testELBRule + `</RuleArn></member><member><IsDefault>false</IsDefault><RuleArn>` + testELBRule + `</RuleArn><Priority>10</Priority><Conditions><member><Field>query-string</Field><Values><member>private-value</member></Values></member></Conditions><Actions>` + testELBActions + `</Actions></member></Rules>`
					}
				case "DescribeListenerCertificates":
					if tc.kind != "aws_lb_listener_certificate" || v.Get("ListenerArn") != testELBListener {
						break
					}
					if v.Get("Marker") == "" {
						return `<Certificates><member><IsDefault>false</IsDefault><CertificateArn>` + testELBCert + `</CertificateArn></member></Certificates><NextMarker>more</NextMarker>`
					}
					if v.Get("Marker") == "more" {
						return `<Certificates><member><IsDefault>true</IsDefault><CertificateArn>` + testELBCert + `</CertificateArn></member><member><IsDefault>false</IsDefault><CertificateArn>` + testELBSNI + `</CertificateArn></member></Certificates>`
					}
				}
				return ""
			})
			if c.Status != "complete" || len(c.Resources) != 1 || c.Resources[0].ID != tc.id {
				t.Fatal(c)
			}
			r := c.Resources[0]
			if r.Ownership == "external" {
				t.Fatal("name is not ownership evidence")
			}
			if tc.dep != "" && !slices.ContainsFunc(r.Links, func(l inventory.Link) bool {
				return l.ID == tc.dep && l.Relation == tc.relation && (l.ID != testELBSNI || l.Region == "global")
			}) {
				t.Fatal(r)
			}
			if (tc.kind == "aws_lb_listener" || tc.kind == "aws_lb_listener_rule") && !slices.Contains(r.Evidence, "authentication-action") {
				t.Fatal(r)
			}
		})
	}
}

func TestInventoryLBDualStackNetworkRules(t *testing.T) {
	network := func(xml string) string {
		return strings.NewReplacer("app/", "net/", "<Type>application</Type>", "<Type>network</Type><IpAddressType>dualstack</IpAddressType>", "HTTPS", "TLS").Replace(xml)
	}
	c := scanTestELB(t, "aws_lb_listener_rule", func(action string, v url.Values) string {
		switch action {
		case "DescribeLoadBalancers":
			return network(testELBLBs)
		case "DescribeListeners":
			return network(testELBListeners)
		case "DescribeTags":
			return testELBTags(v.Get("ResourceArns.member.1"), "")
		case "DescribeRules":
			return network(`<Rules><member><IsDefault>false</IsDefault><RuleArn>` + testELBRule + `</RuleArn><Priority>1</Priority><Actions><member><Type>forward</Type><TargetGroupArn>` + testELBGroup + `</TargetGroupArn></member></Actions></member></Rules>`)
		}
		return ""
	})
	if c.Status != "complete" || len(c.Resources) != 1 || c.Resources[0].ID != network(testELBRule) {
		t.Fatal(c)
	}
}

func TestInventoryLBCoverage(t *testing.T) {
	for _, mode := range []string{"denied", "missing-list", "missing-tags", "wrong-account", "later-denial", "repeated-marker", "duplicate", "child-denial"} {
		t.Run(mode, func(t *testing.T) {
			c := scanTestELB(t, "aws_lb_listener", func(action string, v url.Values) string {
				switch action {
				case "DescribeLoadBalancers":
					switch mode {
					case "denied":
						return "denied"
					case "missing-list":
						return `<Unexpected/>`
					case "wrong-account":
						return strings.ReplaceAll(testELBLBs, "123456789012", "123456789013")
					case "later-denial":
						if v.Get("Marker") != "" {
							return "denied"
						}
						return `<LoadBalancers/><NextMarker>more</NextMarker>`
					case "repeated-marker":
						return `<LoadBalancers/><NextMarker>again</NextMarker>`
					case "duplicate":
						return strings.Replace(testELBLBs, `</LoadBalancers>`, strings.TrimPrefix(testELBLBs, `<LoadBalancers>`), 1)
					}
					return testELBLBs
				case "DescribeTags":
					if mode == "missing-tags" {
						return `<TagDescriptions/>`
					}
					return testELBTags(testELB, "")
				case "DescribeListeners":
					if mode == "child-denial" {
						return "denied"
					}
					return `<Listeners/>`
				}
				return ""
			})
			if mode == "denied" {
				if c.Status != "denied" || c.Permission != "elasticloadbalancing:DescribeLoadBalancers" {
					t.Fatal(c)
				}
			} else if c.Status != "incomplete" {
				t.Fatal(c)
			}
		})
	}
}
