// SPDX-License-Identifier: Apache-2.0
package aws

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestInventoryClusterEligibility(t *testing.T) {
	svc := discoveryService(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, discoveryIdentity)
		}
		return discoveryXML(200, `<DescribeDBClustersResponse><DescribeDBClustersResult><DBClusters>
		<DBCluster><DBClusterIdentifier>a</DBClusterIdentifier><Engine>mysql</Engine><Status>available</Status></DBCluster>
		<DBCluster><DBClusterIdentifier>b</DBClusterIdentifier><Engine>aurora-mysql</Engine><Status>deleting</Status></DBCluster>
		<DBCluster><DBClusterIdentifier>c</DBClusterIdentifier><Engine>docdb</Engine><Status>available</Status></DBCluster>
		</DBClusters></DescribeDBClustersResult></DescribeDBClustersResponse>`)
	})
	cfg, err := svc.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	s, err := scanInventory(t.Context(), cfg, cfg.Region, []string{"aws_rds_cluster"})
	if err != nil {
		t.Fatal(err)
	}
	rows := s.Collections[0].Resources
	if len(rows) != 3 || rows[0].Ownership != "account" || rows[1].Ownership != "unknown" || rows[2].Ownership != "external" {
		t.Fatal(rows)
	}
}

func TestInventoryTrustForms(t *testing.T) {
	const statement = `{"Effect":"Allow","Principal":{"AWS":["arn:aws:iam::123456789012:root"],"Service":"ec2.amazonaws.com"},"Condition":{"StringEquals":{"sts:ExternalId":"not-for-output"}}}`
	for _, raw := range []string{statement, "[" + statement + "]"} {
		got, err := trustedPrincipals(`{"Statement":` + raw + `}`)
		if err != nil || strings.Join(got, ",") != "arn:aws:iam::123456789012:root,ec2.amazonaws.com" {
			t.Fatalf("wrong trust relationships: %v, %v", got, err)
		}
	}
}

func TestInventoryScopeAndPagination(t *testing.T) {
	for _, tc := range []struct {
		mode, status string
		count        int
	}{{"success", "complete", 2}, {"empty", "complete", 0}, {"denied", "denied", 0}, {"later", "incomplete", 1}, {"repeat", "incomplete", 1}, {"switch", "", 0}} {
		t.Run(tc.mode, func(t *testing.T) {
			calls, stsCalls := 0, 0
			svc := discoveryService(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Host, "sts.") {
					stsCalls++
					if tc.mode == "switch" && stsCalls > 1 {
						return discoveryXML(200, strings.ReplaceAll(discoveryIdentity, "123456789012", "111111111111"))
					}
					return discoveryXML(200, discoveryIdentity)
				}
				if err := r.ParseForm(); err != nil || r.Form.Get("Action") != "DescribeVpcs" {
					t.Fatalf("unexpected request: %v", err)
				}
				calls++
				if calls > 2 {
					t.Fatal("repeated cursor")
				}
				if tc.mode == "denied" || tc.mode == "later" && calls == 2 {
					return discoveryXML(403, `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>private-response</Message></Error></Errors></Response>`)
				}
				if tc.mode == "empty" {
					return discoveryXML(200, `<DescribeVpcsResponse><vpcSet/></DescribeVpcsResponse>`)
				}
				if calls == 2 {
					if r.Form.Get("NextToken") != "next" {
						t.Fatal("lost cursor")
					}
					if tc.mode == "repeat" {
						return discoveryXML(200, `<DescribeVpcsResponse><vpcSet/><nextToken>next</nextToken></DescribeVpcsResponse>`)
					}
					return discoveryXML(200, `<DescribeVpcsResponse><vpcSet><item><vpcId>vpc-a</vpcId><ownerId>222222222222</ownerId></item></vpcSet></DescribeVpcsResponse>`)
				}
				return discoveryXML(200, `<DescribeVpcsResponse><vpcSet><item><vpcId>vpc-b</vpcId><ownerId>123456789012</ownerId><cidrBlock>10.0.0.0/16</cidrBlock><tagSet><item><key>private</key><value>private-response</value></item></tagSet></item></vpcSet><nextToken>next</nextToken></DescribeVpcsResponse>`)
			})
			cfg, err := svc.generateConfig()
			if err != nil {
				t.Fatal(err)
			}
			s, err := scanInventory(t.Context(), cfg, cfg.Region, []string{"aws_vpc"})
			if tc.mode == "switch" {
				if err == nil || len(s.Collections) != 0 {
					t.Fatal("account switch did not discard snapshot")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			c := s.Collections[0]
			if c.Status != tc.status || len(c.Resources) != tc.count {
				t.Fatalf("unexpected collection %+v", c)
			}
			if tc.mode == "success" && (c.Resources[0].ID != "vpc-a" || c.Resources[0].Ownership != "external" || c.Resources[1].Config["cidr"] != "10.0.0.0/16") {
				t.Fatal(c)
			}
			b, err := json.Marshal(s)
			if err != nil || strings.Contains(string(b), "private-response") {
				t.Fatal("unexpected disclosure")
			}
		})
	}
}
