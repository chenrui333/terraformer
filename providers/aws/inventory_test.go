// SPDX-License-Identifier: Apache-2.0
package aws

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/chenrui333/terraformer/internal/inventory"
)

const inventoryIdentity = `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account><Arn>arn:aws:sts::123456789012:assumed-role/a/b</Arn><UserId>AROAFIXTURE:b</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>`

func inventoryConfig(client discoveryHTTPClient) aws.Config {
	return aws.Config{
		Region:           "us-east-1",
		Credentials:      credentials.NewStaticCredentialsProvider("fixture-access", "fixture-secret", ""),
		HTTPClient:       client,
		RetryMaxAttempts: 1,
	}
}

func TestInventoryCallerScope(t *testing.T) {
	for _, tc := range []struct{ name, region, identity string }{
		{"endpoint", "us-west-2", inventoryIdentity},
		{"partition", "us-east-1", strings.Replace(inventoryIdentity, "arn:aws:", "arn:aws-cn:", 1)},
		{"account", "us-east-1", strings.Replace(inventoryIdentity, "::123456789012:", "::222222222222:", 1)},
		{"missing ARN", "us-east-1", discoveryIdentity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Host, "sts.") {
					return discoveryXML(200, tc.identity)
				}
				return discoveryXML(200, `<DescribeVpcsResponse><vpcSet/></DescribeVpcsResponse>`)
			})
			s, err := scanInventory(t.Context(), cfg, tc.region, []string{"aws_vpc"})
			if err == nil || len(s.Collections) != 0 {
				t.Fatal("accepted unverifiable inventory scope")
			}
		})
	}
}

func TestInventoryPinsCallerAcrossPages(t *testing.T) {
	page, retrievals := 0, 0
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		page++
		if page == 1 {
			return discoveryXML(200, `<DescribeVpcsResponse><vpcSet/><nextToken>next</nextToken></DescribeVpcsResponse>`)
		}
		if !strings.Contains(r.Header.Get("Authorization"), "Credential=initial/") {
			t.Error("second page signed with unverified credentials")
		}
		return discoveryXML(200, `<DescribeVpcsResponse><vpcSet/></DescribeVpcsResponse>`)
	})
	cfg.Credentials = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		retrievals++
		id := "initial"
		if retrievals > 1 {
			id = "different"
		}
		return aws.Credentials{AccessKeyID: id, SecretAccessKey: "fixture"}, nil
	})
	s, err := scanInventory(t.Context(), cfg, cfg.Region, []string{"aws_vpc"})
	if err != nil || page != 2 || s.Collections[0].Status != "complete" {
		t.Fatalf("scan failed: %+v, %v", s, err)
	}
}

func TestInventoryObjectScope(t *testing.T) {
	for _, tc := range []struct{ kind, region, body string }{
		{"aws_rds_cluster", "us-east-1", `<DescribeDBClustersResponse><DescribeDBClustersResult><DBClusters>
		<DBCluster><DBClusterIdentifier>a</DBClusterIdentifier><DBClusterArn>arn:aws:rds:us-west-2:123456789012:cluster:a</DBClusterArn><Engine>mysql</Engine><Status>available</Status></DBCluster>
		</DBClusters></DescribeDBClustersResult></DescribeDBClustersResponse>`},
		{"aws_db_instance", "us-east-1", `<DescribeDBInstancesResponse><DescribeDBInstancesResult><DBInstances>
		<DBInstance><DBInstanceIdentifier>a</DBInstanceIdentifier><DBInstanceArn>arn:aws:rds:us-east-1:222222222222:db:a</DBInstanceArn><DbiResourceId>db-A</DbiResourceId><Engine>mysql</Engine><DBInstanceStatus>available</DBInstanceStatus></DBInstance>
		</DBInstances></DescribeDBInstancesResult></DescribeDBInstancesResponse>`},
		{"aws_iam_role", "global", `<ListRolesResponse><ListRolesResult><Roles>
		<member><RoleName>a</RoleName><Path>/</Path><Arn>arn:aws-cn:iam::123456789012:role/a</Arn><AssumeRolePolicyDocument>{"Statement":{"Effect":"Allow","Principal":"*"}}</AssumeRolePolicyDocument></member>
		</Roles></ListRolesResult></ListRolesResponse>`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Host, "sts.") {
					return discoveryXML(200, inventoryIdentity)
				}
				return discoveryXML(200, tc.body)
			})
			s, err := scanInventory(t.Context(), cfg, tc.region, []string{tc.kind})
			if err != nil || s.Collections[0].Status != "incomplete" || len(s.Collections[0].Resources) != 0 {
				t.Fatalf("wrong-scope object accepted: %+v, %v", s, err)
			}
		})
	}
}

func TestInventoryScopedRoles(t *testing.T) {
	const roles = `<ListRolesResponse><ListRolesResult><Roles>
	<member><RoleName>managed</RoleName><Path>/aws-service-role/service/</Path><Arn>arn:aws-cn:iam::123456789012:role/aws-service-role/service/managed</Arn><AssumeRolePolicyDocument>{"Statement":{"Effect":"Allow","Principal":"*"}}</AssumeRolePolicyDocument></member>
	<member><RoleName>local</RoleName><Path>/</Path><Arn>arn:aws-cn:iam::123456789012:role/local</Arn><AssumeRolePolicyDocument>{"Statement":{"Effect":"Allow","Principal":{"Service":["b","a","a"]}}}</AssumeRolePolicyDocument></member>
	</Roles><IsTruncated>false</IsTruncated></ListRolesResult></ListRolesResponse>`
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, strings.Replace(inventoryIdentity, "arn:aws:", "arn:aws-cn:", 1))
		}
		return discoveryXML(200, roles)
	})
	cfg.Region = "cn-north-1"
	s, err := scanInventory(t.Context(), cfg, "global", []string{"aws_iam_role"})
	if err != nil {
		t.Fatal(err)
	}
	c := s.Collections[0]
	if c.Status != "complete" || len(c.Resources) != 2 || c.Resources[0].Ownership != "account" || strings.Join(c.Resources[0].Dependencies, ",") != "a,b" || c.Resources[1].Ownership != "external" {
		t.Fatalf("incorrect IAM observations: %+v", c)
	}
}

func TestInventoryDBMemberPartialPage(t *testing.T) {
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		if r.FormValue("Marker") == "next" {
			return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>private-response</Message></Error></ErrorResponse>`)
		}
		return discoveryXML(200, `<DescribeDBInstancesResponse><DescribeDBInstancesResult><DBInstances>
		<DBInstance><DBInstanceIdentifier>a</DBInstanceIdentifier><DBInstanceArn>arn:aws:rds:us-east-1:123456789012:db:a</DBInstanceArn><DbiResourceId>db-A</DbiResourceId><Engine>aurora-mysql</Engine><DBClusterIdentifier>parent</DBClusterIdentifier><DBInstanceStatus>available</DBInstanceStatus></DBInstance>
		</DBInstances><Marker>next</Marker></DescribeDBInstancesResult></DescribeDBInstancesResponse>`)
	})
	s, err := scanInventory(t.Context(), cfg, cfg.Region, []string{"aws_db_instance"})
	if err != nil {
		t.Fatal(err)
	}
	c := s.Collections[0]
	if c.Status != "incomplete" || len(c.Resources) != 1 || c.Resources[0].Ownership != "external" || strings.Join(c.Resources[0].Dependencies, ",") != "parent" {
		t.Fatalf("incorrect partial instance evidence: %+v", c)
	}
}

func TestInventoryClusterEligibility(t *testing.T) {
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		return discoveryXML(200, `<DescribeDBClustersResponse><DescribeDBClustersResult><DBClusters>
		<DBCluster><DBClusterIdentifier>a</DBClusterIdentifier><DBClusterArn>arn:aws:rds:us-east-1:123456789012:cluster:a</DBClusterArn><Engine>mysql</Engine><Status>available</Status></DBCluster>
		<DBCluster><DBClusterIdentifier>b</DBClusterIdentifier><DBClusterArn>arn:aws:rds:us-east-1:123456789012:cluster:b</DBClusterArn><Engine>aurora-mysql</Engine><Status>deleting</Status></DBCluster>
		<DBCluster><DBClusterIdentifier>c</DBClusterIdentifier><DBClusterArn>arn:aws:rds:us-east-1:123456789012:cluster:c</DBClusterArn><Engine>docdb</Engine><Status>available</Status></DBCluster>
		</DBClusters></DescribeDBClustersResult></DescribeDBClustersResponse>`)
	})
	s, err := scanInventory(t.Context(), cfg, cfg.Region, []string{"aws_rds_cluster"})
	if err != nil {
		t.Fatal(err)
	}
	rows := s.Collections[0].Resources
	if len(rows) != 3 || rows[0].Ownership != "account" || rows[1].Ownership != "unknown" || rows[2].Ownership != "external" {
		t.Fatal(rows)
	}
}

func TestInventoryUnprovenDefaultOwnership(t *testing.T) {
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		return discoveryXML(200, `<DescribeVpcsResponse><vpcSet>
		<item><vpcId>vpc-a</vpcId><ownerId>123456789012</ownerId></item>
		<item><vpcId>vpc-b</vpcId><ownerId>123456789012</ownerId><isDefault>true</isDefault></item>
		<item><vpcId>vpc-c</vpcId><ownerId>123456789012</ownerId><isDefault>false</isDefault></item>
		</vpcSet></DescribeVpcsResponse>`)
	})
	s, err := scanInventory(t.Context(), cfg, cfg.Region, []string{"aws_vpc"})
	if err != nil {
		t.Fatal(err)
	}
	rows := s.Collections[0].Resources
	if len(rows) != 3 || rows[0].Ownership != "unknown" || rows[1].Ownership != "external" || rows[2].Ownership != "account" {
		t.Fatal(rows)
	}
}

func TestInventoryAmbiguousPrincipals(t *testing.T) {
	for _, raw := range []string{`{}`, `{"AWS":["a",null]}`, `{"AWS":"a","AWS":"b"}`, `{"Unsupported":"b"}`} {
		if _, err := trustedPrincipals(`{"Statement":{"Effect":"Allow","Principal":` + raw + `}}`); err == nil {
			t.Errorf("accepted ambiguous trust principal %s", raw)
		}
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
	}{
		{"success", "complete", 2}, {"empty", "complete", 0}, {"denied", "denied", 0},
		{"later", "incomplete", 1}, {"repeat", "incomplete", 1}, {"switch", "", 0},
		{"missing list", "incomplete", 0}, {"empty then denied", "incomplete", 0},
		{"disabled", "unavailable", 0}, {"expired", "incomplete", 0},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			calls, stsCalls := 0, 0
			cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Host, "sts.") {
					stsCalls++
					if tc.mode == "switch" && stsCalls > 1 {
						return discoveryXML(200, strings.ReplaceAll(inventoryIdentity, "123456789012", "111111111111"))
					}
					return discoveryXML(200, inventoryIdentity)
				}
				if err := r.ParseForm(); err != nil || r.Form.Get("Action") != "DescribeVpcs" {
					t.Fatalf("unexpected request: %v", err)
				}
				calls++
				if calls > 2 {
					t.Fatal("repeated cursor")
				}
				switch tc.mode {
				case "missing list":
					return discoveryXML(200, `<DescribeVpcsResponse/>`)
				case "empty then denied":
					if calls == 1 {
						return discoveryXML(200, `<DescribeVpcsResponse><vpcSet/><nextToken>next</nextToken></DescribeVpcsResponse>`)
					}
					return discoveryXML(403, `<Response><Errors><Error><Code>UnauthorizedOperation</Code></Error></Errors></Response>`)
				case "disabled":
					return discoveryXML(403, `<Response><Errors><Error><Code>AccessDenied</Code><Message>DescribeVpcs operation is currently disabled.</Message></Error></Errors></Response>`)
				case "expired":
					return discoveryXML(403, `<Response><Errors><Error><Code>ExpiredToken</Code><Message>private-response</Message></Error></Errors></Response>`)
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

func TestInventoryObservedManagers(t *testing.T) {
	const ec2Tag = `<tagSet><item><key>%k</key><value>private-response</value></item></tagSet>`
	const rdsTag = `<TagList><Tag><Key>%k</Key><Value>private-response</Value></Tag></TagList>`
	for _, tc := range []struct{ kind, body, empty, tag string }{
		{"aws_vpc", `<DescribeVpcsResponse><vpcSet><item><vpcId>vpc-12345678</vpcId><ownerId>123456789012</ownerId><isDefault>false</isDefault>%t</item></vpcSet></DescribeVpcsResponse>`, `<tagSet/>`, ec2Tag},
		{"aws_subnet", `<DescribeSubnetsResponse><subnetSet><item><subnetId>subnet-12345678</subnetId><vpcId>vpc-12345678</vpcId><ownerId>123456789012</ownerId><defaultForAz>false</defaultForAz>%t</item></subnetSet></DescribeSubnetsResponse>`, `<tagSet/>`, ec2Tag},
		{"aws_security_group", `<DescribeSecurityGroupsResponse><securityGroupInfo><item><groupId>sg-12345678</groupId><groupName>app</groupName><vpcId>vpc-12345678</vpcId><ownerId>123456789012</ownerId>%t</item></securityGroupInfo></DescribeSecurityGroupsResponse>`, `<tagSet/>`, ec2Tag},
		{"aws_rds_cluster", `<DescribeDBClustersResponse><DescribeDBClustersResult><DBClusters><DBCluster><DBClusterIdentifier>orders</DBClusterIdentifier><DBClusterArn>arn:aws:rds:us-east-1:123456789012:cluster:orders</DBClusterArn><Engine>aurora-mysql</Engine><Status>available</Status>%t</DBCluster></DBClusters></DescribeDBClustersResult></DescribeDBClustersResponse>`, `<TagList/>`, rdsTag},
		{"aws_db_instance", `<DescribeDBInstancesResponse><DescribeDBInstancesResult><DBInstances><DBInstance><DBInstanceIdentifier>orders</DBInstanceIdentifier><DBInstanceArn>arn:aws:rds:us-east-1:123456789012:db:orders</DBInstanceArn><DbiResourceId>db-ABCDEFGHIJKLMNOPQRSTUVWXYZ</DbiResourceId><Engine>mysql</Engine><DBInstanceStatus>available</DBInstanceStatus>%t</DBInstance></DBInstances></DescribeDBInstancesResult></DescribeDBInstancesResponse>`, `<TagList/>`, rdsTag},
	} {
		for _, state := range []struct {
			name, tags, ownership string
			evidence              []string
		}{
			{"not reported", "", "account", []string{"caller-account"}},
			{"untagged", tc.empty, "account", []string{"caller-account", inventory.TagsInspected}},
			{"ordinary", strings.Replace(tc.tag, "%k", "team", 1), "account", []string{"caller-account", inventory.TagsInspected}},
			{"managed", strings.Replace(tc.tag, "%k", "aws:cloudformation:stack-id", 1), "external", []string{"cloudformation-stack-tag"}},
		} {
			t.Run(tc.kind+"/"+state.name, func(t *testing.T) {
				cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
					if strings.HasPrefix(r.URL.Host, "sts.") {
						return discoveryXML(200, inventoryIdentity)
					}
					return discoveryXML(200, strings.Replace(tc.body, "%t", state.tags, 1))
				})
				s, err := scanInventory(t.Context(), cfg, cfg.Region, []string{tc.kind})
				if err != nil {
					t.Fatal(err)
				}
				c := s.Collections[0]
				if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != state.ownership || !slices.Equal(c.Resources[0].Evidence, state.evidence) {
					t.Fatalf("%+v", c)
				}
				if raw, err := json.Marshal(s); err != nil || strings.Contains(string(raw), "private-response") {
					t.Fatal("exported a tag value", err)
				}
			})
		}
	}
}
