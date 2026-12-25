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
)

const auditKMS = "arn:aws:kms:us-east-1:222222222222:key/12345678-1234-1234-1234-123456789012"

func TestInventoryAuditLogGroups(t *testing.T) {
	const group = "arn:aws:logs:us-east-1:123456789012:log-group:app/logs"
	c := computeFixture(t, "aws_cloudwatch_log_group", func(r *http.Request) (*http.Response, error) {
		var in struct {
			NextToken             string
			IncludeLinkedAccounts bool
		}
		if !strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".DescribeLogGroups") || json.NewDecoder(r.Body).Decode(&in) != nil || in.IncludeLinkedAccounts {
			t.Fatal("unexpected log read")
		}
		switch in.NextToken {
		case "":
			return sqsDiscoveryResponse(200, `{"logGroups":[{"logGroupName":"app/logs","arn":"`+group+`:*","logGroupArn":"`+group+`","kmsKeyId":"`+auditKMS+`","retentionInDays":30,"deletionProtectionEnabled":false,"retentionPolicyName":"private-response"}],"nextToken":"more"}`)
		case "more":
			return sqsDiscoveryResponse(200, `{"logGroups":[{"logGroupName":"/aws/lambda/fn","arn":"arn:aws:logs:us-east-1:123456789012:log-group:/aws/lambda/fn:*"},{"logGroupName":"other","logGroupArn":"arn:aws:logs:us-east-1:222222222222:log-group:other"},{"logGroupName":"missing"}]}`)
		}
		t.Fatal("unexpected cursor")
		return nil, nil
	})
	if c.Status != inventory.Complete || len(c.Resources) != 4 {
		t.Fatal(c)
	}
	app := c.Resources[1]
	if app.ID != "app/logs" || app.Ownership != "account" || app.Config["retention_in_days"] != "30" || app.Config["deletion_protection_enabled"] != "false" || app.Config["kms_key_id"] != auditKMS || !slices.Contains(app.Links, inventory.Link{Relation: "encryption_key", Type: "aws_kms_key", ID: "12345678-1234-1234-1234-123456789012", Account: "222222222222", Region: "us-east-1"}) {
		t.Fatal(app)
	}
	if c.Resources[0].Ownership != "unknown" || c.Resources[2].Ownership != "unknown" || c.Resources[3].OwnerAccount != "222222222222" || c.Resources[3].Ownership != "external" {
		t.Fatal(c)
	}
}

func TestInventoryAuditVaults(t *testing.T) {
	c := computeFixture(t, "aws_backup_vault", func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || strings.TrimSuffix(r.URL.Path, "/") != "/backup-vaults" || r.URL.Query().Get("vaultType") != "BACKUP_VAULT" {
			t.Fatal("unexpected backup read")
		}
		return discoveryXML(200, `{"BackupVaultList":[
			{"BackupVaultName":"archive","BackupVaultArn":"arn:aws:backup:us-east-1:123456789012:backup-vault:archive","VaultType":"BACKUP_VAULT","VaultState":"AVAILABLE","Locked":true,"MinRetentionDays":7,"MaxRetentionDays":90,"EncryptionKeyArn":"`+auditKMS+`","CreatorRequestId":"private-response"},
			{"BackupVaultName":"Default","BackupVaultArn":"arn:aws:backup:us-east-1:123456789012:backup-vault:Default","VaultType":"BACKUP_VAULT","VaultState":"AVAILABLE"},
			{"BackupVaultName":"shared","BackupVaultArn":"arn:aws:backup:us-east-1:222222222222:backup-vault:shared","VaultType":"BACKUP_VAULT","VaultState":"AVAILABLE"},
			{"BackupVaultName":"missing","VaultType":"BACKUP_VAULT","VaultState":"AVAILABLE"},
			{"BackupVaultName":"aws/efs/automatic-backup-vault","VaultType":"BACKUP_VAULT"},
			{"BackupVaultName":"isolated","VaultType":"LOGICALLY_AIR_GAPPED_BACKUP_VAULT"}]}`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 4 || c.Resources[0].Ownership != "unknown" || c.Resources[2].Ownership != "unknown" || c.Resources[3].OwnerAccount != "222222222222" {
		t.Fatal(c)
	}
	v := c.Resources[1]
	if v.ID != "archive" || v.Ownership != "account" || v.Config["locked"] != "true" || v.Config["min_retention_days"] != "7" || v.Config["max_retention_days"] != "90" || len(v.Links) != 1 || v.Links[0].Type != "aws_kms_key" || v.Links[0].Account != "222222222222" {
		t.Fatal(v)
	}
}

func TestInventoryAuditFlowLogs(t *testing.T) {
	c := computeFixture(t, "aws_flow_log", func(r *http.Request) (*http.Response, error) {
		if r.FormValue("Action") != "DescribeFlowLogs" {
			t.Fatal("unexpected network read")
		}
		return discoveryXML(200, `<DescribeFlowLogsResponse><flowLogSet>
		<item><flowLogId>fl-12345678</flowLogId><resourceId>vpc-12345678</resourceId><flowLogStatus>ACTIVE</flowLogStatus><trafficType>ALL</trafficType>
		<deliverLogsPermissionArn>arn:aws:iam::123456789012:role/team/delivery</deliverLogsPermissionArn><logDestinationType>cloud-watch-logs</logDestinationType>
		<logDestination>arn:aws:logs:us-east-1:222222222222:log-group:app/logs:*</logDestination><logGroupName>app/logs</logGroupName>
		<logFormat>private-response</logFormat><deliverLogsErrorMessage>private-response</deliverLogsErrorMessage></item>
		<item><flowLogId>fl-abcdef12345678901</flowLogId><logDestinationType>s3</logDestinationType><logDestination>arn:aws:s3:::archive/private-response</logDestination></item>
		</flowLogSet></DescribeFlowLogsResponse>`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 2 || c.Resources[1].Config["destination_bucket"] != "archive" || len(c.Resources[1].Links) != 0 {
		t.Fatal(c)
	}
	f := c.Resources[0]
	if f.ID != "fl-12345678" || f.Ownership != "unknown" || f.Config["traffic_type"] != "ALL" || f.Config["status"] != "ACTIVE" {
		t.Fatal(f)
	}
	for _, link := range []inventory.Link{
		{Relation: "source", Type: "aws_vpc", ID: "vpc-12345678", Inferred: true},
		{Relation: "delivery-role", Type: "aws_iam_role", ID: "delivery", Account: "123456789012", Region: "global"},
		{Relation: "destination", Type: "aws_cloudwatch_log_group", ID: "app/logs", Account: "222222222222", Region: "us-east-1"},
	} {
		if !slices.Contains(f.Links, link) {
			t.Fatal(f)
		}
	}
}

func TestInventoryAuditScope(t *testing.T) {
	for _, tc := range []struct{ kind, body string }{
		{"aws_cloudwatch_log_group", `{"logGroups":[{"logGroupName":"app","arn":"arn:aws-cn:logs:us-east-1:123456789012:log-group:app:*"}]}`},
		{"aws_cloudwatch_log_group", `{"logGroups":[{"logGroupName":"app","arn":"arn:aws:logs:us-east-1:123456789012:log-group:app:*","logGroupArn":"arn:aws:logs:us-east-1:222222222222:log-group:app"}]}`},
		{"aws_backup_vault", `{"BackupVaultList":[{"BackupVaultName":"archive","VaultType":"BACKUP_VAULT","BackupVaultArn":"arn:aws:backup:us-west-2:123456789012:backup-vault:archive"}]}`},
		{"aws_flow_log", `<DescribeFlowLogsResponse><flowLogSet><item><flowLogId>fl-12345678</flowLogId><logDestination>arn:aws:logs:us-west-2:123456789012:log-group:app</logDestination><deliverLogsPermissionArn>arn:aws-cn:iam::123456789012:role/delivery</deliverLogsPermissionArn></item></flowLogSet></DescribeFlowLogsResponse>`},
	} {
		c := computeFixture(t, tc.kind, func(*http.Request) (*http.Response, error) { return discoveryXML(200, tc.body) })
		if c.Status != inventory.Incomplete || len(c.Resources) != 0 && (tc.kind != "aws_flow_log" || len(c.Resources[0].Links) != 0) {
			t.Fatal(c)
		}
	}
}

func TestInventoryAuditPagination(t *testing.T) {
	for _, tc := range []struct{ kind, page string }{
		{"aws_cloudwatch_log_group", `{"logGroups":[],"nextToken":"more"}`},
		{"aws_backup_vault", `{"BackupVaultList":[],"NextToken":"more"}`},
		{"aws_flow_log", `<DescribeFlowLogsResponse><flowLogSet/><nextToken>more</nextToken></DescribeFlowLogsResponse>`},
	} {
		for _, mode := range []string{"repeat", "denied"} {
			t.Run(tc.kind+"/"+mode, func(t *testing.T) {
				calls := 0
				c := computeFixture(t, tc.kind, func(*http.Request) (*http.Response, error) {
					calls++
					if calls > 2 {
						t.Fatal("continued past failed cursor")
					}
					if calls == 2 && mode == "denied" {
						if tc.kind == "aws_flow_log" {
							return discoveryXML(403, `<Response><Errors><Error><Code>UnauthorizedOperation</Code></Error></Errors></Response>`)
						}
						return sqsDiscoveryResponse(403, `{"__type":"AccessDeniedException"}`)
					}
					return discoveryXML(200, tc.page)
				})
				if calls != 2 || c.Status != inventory.Incomplete || c.Permission != "" || len(c.Resources) != 0 {
					t.Fatal(c)
				}
			})
		}
	}
}
