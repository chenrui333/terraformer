// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"github.com/aws/aws-sdk-go-v2/service/efs"
	efstypes "github.com/aws/aws-sdk-go-v2/service/efs/types"
	"github.com/aws/smithy-go"
)

var efsAllowEmptyValues = []string{"tags."}

const (
	efsAccessPointResourceType              = "aws_efs_access_point"
	efsBackupPolicyResourceType             = "aws_efs_backup_policy"
	efsFileSystemResourceType               = "aws_efs_file_system"
	efsFileSystemPolicyResourceType         = "aws_efs_file_system_policy"
	efsMountTargetResourceType              = "aws_efs_mount_target"
	efsReplicationConfigurationResourceType = "aws_efs_replication_configuration"
)

type EfsGenerator struct {
	AWSService
}

func (g *EfsGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := efs.NewFromConfig(config)
	loadFileSystems := g.shouldLoadEFSResource(efsFileSystemResourceType)
	loadMountTargets := g.shouldLoadEFSResource(efsMountTargetResourceType)
	loadFileSystemPolicies := g.shouldLoadEFSResource(efsFileSystemPolicyResourceType)
	if loadFileSystems || loadMountTargets || loadFileSystemPolicies {
		if err := g.loadFileSystem(svc, loadFileSystems, loadMountTargets, loadFileSystemPolicies); err != nil {
			return err
		}
	}
	if g.shouldLoadEFSResource(efsBackupPolicyResourceType) {
		if err := g.loadBackupPolicies(svc); err != nil {
			return err
		}
	}
	if g.shouldLoadEFSResource(efsReplicationConfigurationResourceType) {
		if err := g.loadReplicationConfigurations(svc, config.Region); err != nil {
			return err
		}
	}
	if g.shouldLoadEFSResource(efsAccessPointResourceType) {
		if err := g.loadAccessPoint(svc); err != nil {
			return err
		}
	}
	return nil
}

func (g *EfsGenerator) shouldLoadEFSResource(serviceNames ...string) bool {
	return selectsAWSResource(g.Filter, []string{"efs_"}, serviceNames...)
}

func (g *EfsGenerator) loadFileSystem(svc *efs.Client, loadFileSystems, loadMountTargets, loadFileSystemPolicies bool) error {
	p := efs.NewDescribeFileSystemsPaginator(svc, &efs.DescribeFileSystemsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, fileSystem := range page.FileSystems {
			fileSystemID := StringValue(fileSystem.FileSystemId)
			if fileSystemID == "" {
				continue
			}
			if loadFileSystems {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					fileSystemID,
					fileSystemID,
					efsFileSystemResourceType,
					"aws",
					efsAllowEmptyValues))
			}

			if loadMountTargets {
				mountTargetPaginator := efs.NewDescribeMountTargetsPaginator(svc, &efs.DescribeMountTargetsInput{
					FileSystemId: fileSystem.FileSystemId,
				})
				for mountTargetPaginator.HasMorePages() {
					targetsResponse, err := mountTargetPaginator.NextPage(context.TODO())
					if err != nil {
						return fmt.Errorf("describe efs mount targets for %s: %w", fileSystemID, err)
					}
					for _, mountTarget := range targetsResponse.MountTargets {
						if resource, ok := newEFSMountTargetResource(StringValue(mountTarget.MountTargetId)); ok {
							g.Resources = append(g.Resources, resource)
						}
					}
				}
			}

			if loadFileSystemPolicies {
				policyResponse, err := svc.DescribeFileSystemPolicy(context.TODO(), &efs.DescribeFileSystemPolicyInput{
					FileSystemId: fileSystem.FileSystemId,
				})
				if efsFileSystemPolicyMissing(err) {
					continue
				}
				if err != nil {
					return fmt.Errorf("describe efs file system policy for %s: %w", fileSystemID, err)
				}
				if policyResponse == nil {
					continue
				}
				if resource, ok := newEFSFileSystemPolicyResource(fileSystemID, StringValue(policyResponse.Policy)); ok {
					g.Resources = append(g.Resources, resource)
				}
			}
		}
	}
	return nil
}

func (g *EfsGenerator) loadBackupPolicies(svc *efs.Client) error {
	p := efs.NewDescribeFileSystemsPaginator(svc, &efs.DescribeFileSystemsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, fileSystem := range page.FileSystems {
			fileSystemID := StringValue(fileSystem.FileSystemId)
			if fileSystemID == "" {
				continue
			}
			//listcheck:allow error file systems without automatic backups have no policy
			backupResponse, err := svc.DescribeBackupPolicy(context.TODO(), &efs.DescribeBackupPolicyInput{
				FileSystemId: fileSystem.FileSystemId,
			})
			if efsBackupPolicyUnavailable(err) {
				continue
			}
			if err != nil {
				return fmt.Errorf("describe efs backup policy for %s: %w", fileSystemID, err)
			}
			if backupResponse == nil || backupResponse.BackupPolicy == nil {
				continue
			}
			g.countUnready(efsBackupPolicyStatusImportable(backupResponse.BackupPolicy.Status), efsBackupPolicyResourceType, fileSystemID, importreport.ReasonNotReady)
			if resource, ok := newEFSBackupPolicyResource(fileSystemID, backupResponse.BackupPolicy.Status); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *EfsGenerator) loadReplicationConfigurations(svc *efs.Client, localRegion string) error {
	p := efs.NewDescribeReplicationConfigurationsPaginator(svc, &efs.DescribeReplicationConfigurationsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			if efsReplicationConfigurationMissing(err) {
				return nil
			}
			return err
		}
		for _, replication := range page.Replications {
			g.countUnreadyReplication(replication, localRegion)
			if resource, ok := newEFSReplicationConfigurationResource(replication, localRegion); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func efsFileSystemPolicyMissing(err error) bool {
	var notFound *efstypes.PolicyNotFound
	if errors.As(err, &notFound) {
		return true
	}

	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == "PolicyNotFound"
}

func efsBackupPolicyUnavailable(err error) bool {
	if efsFileSystemPolicyMissing(err) {
		return true
	}

	var validation *efstypes.ValidationException
	if errors.As(err, &validation) {
		return true
	}

	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == "ValidationException"
}

func efsReplicationConfigurationMissing(err error) bool {
	var notFound *efstypes.ReplicationNotFound
	if errors.As(err, &notFound) {
		return true
	}

	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == "ReplicationNotFound"
}

func newEFSMountTargetResource(mountTargetID string) (terraformutils.Resource, bool) {
	if mountTargetID == "" {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewSimpleResource(
		mountTargetID,
		mountTargetID,
		efsMountTargetResourceType,
		"aws",
		efsAllowEmptyValues), true
}

func newEFSFileSystemPolicyResource(fileSystemID, policy string) (terraformutils.Resource, bool) {
	if fileSystemID == "" || policy == "" {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		fileSystemID,
		fileSystemID,
		efsFileSystemPolicyResourceType,
		"aws",
		map[string]string{
			"file_system_id": fileSystemID,
			"policy":         policy,
		},
		efsAllowEmptyValues,
		map[string]interface{}{}), true
}

func newEFSBackupPolicyResource(fileSystemID string, status efstypes.Status) (terraformutils.Resource, bool) {
	if fileSystemID == "" || !efsBackupPolicyStatusImportable(status) {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		fileSystemID,
		fileSystemID,
		efsBackupPolicyResourceType,
		"aws",
		map[string]string{
			"file_system_id":         fileSystemID,
			"backup_policy.#":        "1",
			"backup_policy.0.status": string(status),
		},
		efsAllowEmptyValues,
		map[string]interface{}{}), true
}

func efsBackupPolicyStatusImportable(status efstypes.Status) bool {
	return status == efstypes.StatusEnabled || status == efstypes.StatusDisabled
}

func newEFSReplicationConfigurationResource(replication efstypes.ReplicationConfigurationDescription, localRegion string) (terraformutils.Resource, bool) {
	sourceFileSystemID := StringValue(replication.SourceFileSystemId)
	if sourceFileSystemID == "" {
		return terraformutils.Resource{}, false
	}
	importID, ok := efsReplicationConfigurationImportID(replication, localRegion)
	if !ok {
		return terraformutils.Resource{}, false
	}
	return terraformutils.NewResource(
		importID,
		importID,
		efsReplicationConfigurationResourceType,
		"aws",
		map[string]string{
			"source_file_system_id": sourceFileSystemID,
		},
		efsAllowEmptyValues,
		map[string]interface{}{}), true
}

func efsReplicationConfigurationImportID(replication efstypes.ReplicationConfigurationDescription, localRegion string) (string, bool) {
	sourceFileSystemID := StringValue(replication.SourceFileSystemId)
	if sourceFileSystemID == "" {
		return "", false
	}
	if sourceRegion := StringValue(replication.SourceFileSystemRegion); localRegion != "" && sourceRegion != "" && localRegion != sourceRegion {
		for _, destination := range replication.Destinations {
			destinationFileSystemID := StringValue(destination.FileSystemId)
			if destinationFileSystemID == "" || StringValue(destination.Region) != localRegion {
				continue
			}
			if !efsReplicationStatusImportable(destination.Status) {
				return "", false
			}
			return destinationFileSystemID, true
		}
		return "", false
	}
	for _, destination := range replication.Destinations {
		destinationFileSystemID := StringValue(destination.FileSystemId)
		if destinationFileSystemID == "" || !efsReplicationStatusImportable(destination.Status) {
			continue
		}
		return sourceFileSystemID, true
	}
	return "", false
}

func (g *EfsGenerator) countUnreadyReplication(replication efstypes.ReplicationConfigurationDescription, localRegion string) {
	if _, ok := efsReplicationConfigurationImportID(replication, localRegion); ok {
		return
	}
	id := StringValue(replication.SourceFileSystemId)
	sourceRegion := StringValue(replication.SourceFileSystemRegion)
	remote := localRegion != "" && sourceRegion != "" && localRegion != sourceRegion
	for _, destination := range replication.Destinations {
		if StringValue(destination.FileSystemId) == "" || (remote && StringValue(destination.Region) != localRegion) {
			continue
		}
		if remote {
			id = StringValue(destination.FileSystemId)
		}
		g.countUnready(efsReplicationStatusImportable(destination.Status), efsReplicationConfigurationResourceType, id, awsStateReason(string(destination.Status)))
		return
	}
}

func efsReplicationStatusImportable(status efstypes.ReplicationStatus) bool {
	return status == efstypes.ReplicationStatusEnabled || status == efstypes.ReplicationStatusPaused
}

func (g *EfsGenerator) loadAccessPoint(svc *efs.Client) error {
	p := efs.NewDescribeAccessPointsPaginator(svc, &efs.DescribeAccessPointsInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, fileSystem := range page.AccessPoints {
			id := StringValue(fileSystem.AccessPointId)
			if id == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				id,
				id,
				efsAccessPointResourceType,
				"aws",
				efsAllowEmptyValues))
		}
	}
	return nil
}

// PostConvertHook for add policy json as heredoc
func (g *EfsGenerator) PostConvertHook() error {
	for i, resource := range g.Resources {
		if resource.InstanceInfo.Type == efsFileSystemResourceType {
			// EFS sets this protection on a replica. The provider reads the
			// value but does not accept it as an argument.
			for _, protection := range nestedBlocks(resource.Item, "protection") {
				if protection["replication_overwrite"] == string(efstypes.ReplicationOverwriteProtectionReplicating) {
					delete(resource.Item, "protection")
				}
			}
		}
		if resource.InstanceInfo.Type == efsFileSystemPolicyResourceType {
			if val, ok := g.Resources[i].Item["policy"]; ok {
				policy := g.escapeAwsInterpolation(val.(string))
				g.Resources[i].Item["policy"] = fmt.Sprintf(`<<POLICY
%s
POLICY`, policy)
			}
		}
	}
	return nil
}
