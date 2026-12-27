// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_backup_plan", "backup:ListBackupPlans", inventoryBackupPlans)
	registerInventory("aws_backup_selection", "backup:ListBackupPlans", inventoryBackupPlans)
	registerInventory("aws_backup_vault_lock_configuration", "backup:ListBackupVaults", inventoryVaultLocks)
}

func inventoryBackupPlans(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*backupSDKReader)(backup.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListBackupPlans(ctx, &backup.ListBackupPlansInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.BackupPlansList == nil {
			return nil, errDataShape
		}
		for _, v := range p.BackupPlansList {
			id := aws.ToString(v.BackupPlanId)
			resource := computeARN(aws.ToString(v.BackupPlanArn), "backup", cfg.Region, account)
			// The service reference and the API reference disagree on the form.
			if resource != "backup-plan:"+id && resource != "plan:"+id || !computeID("aws_backup_plan", id) || !seen.first(id) {
				c.Status = inventory.Incomplete
				continue
			}
			managed := strings.Contains(id, "/")
			if c.Type == "aws_backup_plan" {
				err = backupPlan(ctx, client, c, account, id, aws.ToString(v.BackupPlanName), managed)
			} else {
				err = backupSelections(ctx, client, c, cfg.Region, account, id, managed)
			}
			if err != nil {
				c.Status = inventory.Incomplete
				if !awsDenied(err) && !backupResourceMissing(err) || awsCredentialRefreshFailed(err) {
					return nil, err
				}
			}
		}
		return p.NextToken, nil
	})
}

func backupPlan(ctx context.Context, client *backupSDKReader, c *inventory.Collection, account, id, name string, managed bool) error {
	out, err := client.GetBackupPlan(ctx, &backup.GetBackupPlanInput{BackupPlanId: &id})
	if err != nil && !awsDenied(err) {
		return err
	}
	config := map[string]string{}
	r := addObservation(c, account, id, name, account, managed, config)
	if err != nil {
		return err // The list still shows that the plan exists.
	}
	if out.BackupPlan == nil || aws.ToString(out.BackupPlanId) != id {
		return errDataShape
	}
	copies, continuous := 0, 0
	var remove, cold []int64
	for i := range out.BackupPlan.Rules {
		rule := &out.BackupPlan.Rules[i]
		copies += len(rule.CopyActions)
		if aws.ToBool(rule.EnableContinuousBackup) {
			continuous++
		}
		if rule.Lifecycle != nil {
			remove = append(remove, aws.ToInt64(rule.Lifecycle.DeleteAfterDays))
			cold = append(cold, aws.ToInt64(rule.Lifecycle.MoveToColdStorageAfterDays))
		}
		if vault := aws.ToString(rule.TargetBackupVaultName); computeID("aws_backup_vault", vault) {
			computeLinks(r, "vault", "aws_backup_vault", vault)
		}
	}
	config["rule_count"] = strconv.Itoa(len(out.BackupPlan.Rules))
	config["copy_action_count"] = strconv.Itoa(copies)
	config["continuous_backup_rule_count"] = strconv.Itoa(continuous)
	backupDays(config, "delete_after_days", remove)
	backupDays(config, "cold_storage_after_days", cold)
	return nil
}

// Rules without a period keep their recovery points where they are.
func backupDays(config map[string]string, field string, days []int64) {
	slices.Sort(days)
	var set []string
	for _, n := range slices.Compact(days) {
		if n > 0 {
			set = append(set, strconv.FormatInt(n, 10))
		}
	}
	inventory.SetOptional(config, field, strings.Join(set, ","), true)
}

func backupSelections(ctx context.Context, client *backupSDKReader, c *inventory.Collection, region, account, plan string, managed bool) error {
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListBackupSelections(ctx, &backup.ListBackupSelectionsInput{BackupPlanId: &plan, NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.BackupSelectionsList == nil {
			return nil, errDataShape
		}
		for _, v := range p.BackupSelectionsList {
			id := aws.ToString(v.SelectionId)
			if aws.ToString(v.BackupPlanId) != plan || !computeID(c.Type, id) || !seen.first(id) {
				c.Status = inventory.Incomplete
				continue
			}
			config := map[string]string{}
			r := addObservation(c, account, id, aws.ToString(v.SelectionName), account, managed, config)
			computeLinks(r, "plan", "aws_backup_plan", plan)
			role, err := computePrincipal("role", aws.ToString(v.IamRoleArn), region, "")
			if err != nil {
				c.Status = inventory.Incomplete
			} else {
				r.Links = append(r.Links, role)
			}
			out, err := client.GetBackupSelection(ctx, &backup.GetBackupSelectionInput{BackupPlanId: &plan, SelectionId: &id})
			if err != nil {
				c.Status = inventory.Incomplete
				if !awsDenied(err) || awsCredentialRefreshFailed(err) {
					return nil, err
				}
				continue
			}
			if out.BackupSelection == nil {
				return nil, errDataShape
			}
			selectionFields(config, out.BackupSelection)
		}
		return p.NextToken, nil
	})
}

// Resource ARNs and tag values stay out. They name objects of any service.
func selectionFields(config map[string]string, v *backuptypes.BackupSelection) {
	conditions := len(v.ListOfTags)
	if m := v.Conditions; m != nil {
		conditions += len(m.StringEquals) + len(m.StringLike) + len(m.StringNotEquals) + len(m.StringNotLike)
	}
	config["resource_count"] = strconv.Itoa(len(v.Resources))
	config["excluded_resource_count"] = strconv.Itoa(len(v.NotResources))
	config["tag_condition_count"] = strconv.Itoa(conditions)
	config["all_resources"] = strconv.FormatBool(slices.Contains(v.Resources, "*"))
}

// The vault list already reports each lock, so this adds no calls.
func inventoryVaultLocks(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*backupSDKReader)(backup.NewFromConfig(cfg))
	s := dataScope{c, cfg.Region, account}
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.ListBackupVaults(ctx, &backup.ListBackupVaultsInput{NextToken: token, ByVaultType: backuptypes.VaultTypeBackupVault})
		if err != nil {
			return nil, err
		}
		if p.BackupVaultList == nil {
			return nil, errDataShape
		}
		for _, v := range p.BackupVaultList {
			name := aws.ToString(v.BackupVaultName)
			if strings.HasPrefix(name, "aws/") || v.VaultType != "" && v.VaultType != backuptypes.VaultTypeBackupVault {
				continue
			}
			if !computeID(c.Type, name) || !seen.first(name) || v.VaultType == "" {
				c.Status = inventory.Incomplete
				continue
			}
			if !backupVaultLockConfigured(v) {
				continue
			}
			fields := map[string]string{}
			dataInt(fields, "min_retention_days", v.MinRetentionDays, true)
			dataInt(fields, "max_retention_days", v.MaxRetentionDays, true)
			// Only a compliance lock has a date after which nobody can remove it.
			fields["compliance_mode"] = strconv.FormatBool(v.LockDate != nil)
			r := s.observe(name, v.BackupVaultArn, "backup", "backup-vault:"+name, true, fields)
			dataLink(r, "vault", "aws_backup_vault", name)
		}
		return p.NextToken, nil
	})
}
