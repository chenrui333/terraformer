// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
)

const (
	ebsVolumeResourceType                   = "aws_ebs_volume"
	ebsVolumeAttachmentResourceType         = "aws_volume_attachment"
	ebsSnapshotResourceType                 = "aws_ebs_snapshot"
	ebsFastSnapshotRestoreResourceType      = "aws_ebs_fast_snapshot_restore"
	ebsEncryptionByDefaultResourceType      = "aws_ebs_encryption_by_default"
	ebsDefaultKMSKeyResourceType            = "aws_ebs_default_kms_key"
	ebsEncryptionByDefaultImportID          = "default"
	ebsEncryptionByDefaultResourceName      = "ebs-encryption-by-default"
	ebsFastSnapshotRestoreImportIDSeparator = ","
	ebsSelfOwnerID                          = "self"
)

var ebsAllowEmptyValues = []string{"tags."}

type EbsGenerator struct {
	AWSService
}

func (g *EbsGenerator) volumeAttachmentID(device, volumeID, instanceID string) string {
	return fmt.Sprintf("vai-%d", terraformutils.HashString(fmt.Sprintf("%s-%s-%s-", device, instanceID, volumeID)))
}

func (g *EbsGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*ec2SDKReader)(ec2.NewFromConfig(config))
	if err := g.loadVolumes(svc); err != nil {
		return err
	}
	if g.shouldLoadEBSResource("ebs_snapshot") {
		if err := g.loadSnapshots(svc); err != nil {
			return err
		}
	}
	if g.shouldLoadEBSResource("ebs_fast_snapshot_restore") {
		if err := g.loadFastSnapshotRestores(svc); err != nil {
			return err
		}
	}
	if err := g.loadAccountSettings(svc, kms.NewFromConfig(config)); err != nil {
		return err
	}
	return nil
}

func (g *EbsGenerator) loadVolumes(svc *ec2SDKReader) error {
	loadVolumes := g.shouldLoadEBSResource("ebs_volume")
	loadVolumeAttachments := g.shouldLoadEBSResource("volume_attachment")
	if !loadVolumes && !loadVolumeAttachments {
		return nil
	}
	filters := g.Filter
	if loadVolumeAttachments {
		// The tags that select volumes say nothing about selected attachments.
		// A filter without a type applies to both.
		filters = slices.DeleteFunc(slices.Clone(filters), func(filter terraformutils.ResourceFilter) bool { return filter.ServiceName != "" })
	}
	p := ec2.NewDescribeVolumesPaginator(svc, &ec2.DescribeVolumesInput{
		Filters: awsTagFilters(filters, "ebs_volume"),
	})
	volumes, attachments := g.Selection(terraformutils.Kind{Name: "ebs_volume"}), g.Selection(terraformutils.Kind{Name: "volume_attachment"})
	for p.HasMorePages() {
		page, e := p.NextPage(context.TODO())
		if e != nil {
			return e
		}
		for _, volume := range page.Volumes {
			keepVolume := loadVolumes && volumes.Emits(StringValue(volume.VolumeId)) && awsTagsMatch(g.Filter, "ebs_volume", volume.Tags)
			var kept []types.VolumeAttachment
			for _, attachment := range volume.Attachments {
				if loadVolumeAttachments && attachments.Emits(g.volumeAttachmentID(StringValue(attachment.Device), StringValue(attachment.VolumeId), StringValue(attachment.InstanceId))) {
					kept = append(kept, attachment)
				}
			}
			if !keepVolume && len(kept) == 0 {
				continue
			}
			isRootDevice := false // Let's leave root device configuration to be done in ec2_instance resources

			attached := volume.Attachments
			if aws.ToBool(volume.MultiAttachEnabled) {
				attached = nil // It cannot be a root device.
			}
			for _, attachment := range attached {
				//listcheck:allow NextToken selects one instance by ID
				instances, err := svc.DescribeInstances(context.TODO(), &ec2.DescribeInstancesInput{
					InstanceIds: []string{StringValue(attachment.InstanceId)},
				})
				if err != nil {
					return fmt.Errorf(
						"describe EC2 instance %s for EBS volume %s: %w",
						StringValue(attachment.InstanceId),
						StringValue(volume.VolumeId),
						err,
					)
				}
				for _, reservation := range instances.Reservations {
					for _, instance := range reservation.Instances {
						if StringValue(instance.RootDeviceName) == StringValue(attachment.Device) {
							isRootDevice = true
						}
					}
				}
			}

			if !isRootDevice {
				if keepVolume {
					g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
						StringValue(volume.VolumeId),
						StringValue(volume.VolumeId),
						ebsVolumeResourceType,
						"aws",
						ebsAllowEmptyValues,
					))
				}

				for _, attachment := range kept {
					reason := awsStateReason(string(attachment.State))
					if attachment.State == types.VolumeAttachmentStateBusy {
						reason = importreport.ReasonDeleted // detaching, but still mounted
					}
					g.countUnready(attachment.State == types.VolumeAttachmentStateAttached, ebsVolumeAttachmentResourceType, g.volumeAttachmentID(StringValue(attachment.Device), StringValue(attachment.VolumeId), StringValue(attachment.InstanceId)), reason)
					if attachment.State == types.VolumeAttachmentStateAttached {
						attachmentID := g.volumeAttachmentID(
							StringValue(attachment.Device),
							StringValue(attachment.VolumeId),
							StringValue(attachment.InstanceId))
						g.Resources = append(g.Resources, terraformutils.NewResource(
							attachmentID,
							StringValue(attachment.InstanceId)+":"+StringValue(attachment.Device),
							ebsVolumeAttachmentResourceType,
							"aws",
							map[string]string{
								"device_name": StringValue(attachment.Device),
								"volume_id":   StringValue(attachment.VolumeId),
								"instance_id": StringValue(attachment.InstanceId),
							},
							[]string{},
							map[string]interface{}{},
						))
					}
				}
			}
		}
	}
	return nil
}

func (g *EbsGenerator) loadSnapshots(svc *ec2SDKReader) error {
	p := ec2.NewDescribeSnapshotsPaginator(svc, &ec2.DescribeSnapshotsInput{
		Filters:  awsTagFilters(g.Filter, "ebs_snapshot"),
		OwnerIds: []string{ebsSelfOwnerID},
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, snapshot := range page.Snapshots {
			reason := awsStateReason(string(snapshot.State))
			if snapshot.State == types.SnapshotStateRecoverable {
				reason = importreport.ReasonDeleted // in the Recycle Bin
			}
			g.countUnready(snapshot.State == types.SnapshotStateCompleted, ebsSnapshotResourceType, StringValue(snapshot.SnapshotId), reason)
			if resource, ok := newEBSSnapshotResource(snapshot); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *EbsGenerator) loadFastSnapshotRestores(svc *ec2SDKReader) error {
	p := ec2.NewDescribeFastSnapshotRestoresPaginator(svc, &ec2.DescribeFastSnapshotRestoresInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, restore := range page.FastSnapshotRestores {
			reason := importreport.ReasonNotReady
			if restore.State == types.FastSnapshotRestoreStateCodeDisabling || restore.State == types.FastSnapshotRestoreStateCodeDisabled {
				reason = importreport.ReasonDeleted
			}
			g.countUnready(restore.State == types.FastSnapshotRestoreStateCodeEnabled, ebsFastSnapshotRestoreResourceType, ebsFastSnapshotRestoreImportID(StringValue(restore.AvailabilityZone), StringValue(restore.SnapshotId)), reason)
			if resource, ok := newEBSFastSnapshotRestoreResource(restore); ok {
				g.Resources = append(g.Resources, resource)
			}
		}
	}
	return nil
}

func (g *EbsGenerator) loadAccountSettings(svc *ec2SDKReader, kmsSvc *kms.Client) error {
	if g.shouldLoadEBSResource("ebs_encryption_by_default") {
		encryption, err := svc.GetEbsEncryptionByDefault(context.TODO(), &ec2.GetEbsEncryptionByDefaultInput{})
		if err != nil {
			return err
		}
		if resource, ok := newEBSEncryptionByDefaultResource(aws.ToBool(encryption.EbsEncryptionByDefault)); ok {
			g.Resources = append(g.Resources, resource)
		}
	}

	if g.shouldLoadEBSResource("ebs_default_kms_key") {
		defaultKey, err := svc.GetEbsDefaultKmsKeyId(context.TODO(), &ec2.GetEbsDefaultKmsKeyIdInput{})
		if err != nil {
			return err
		}
		defaultKeyID := StringValue(defaultKey.KmsKeyId)
		if !ebsDefaultKMSKeyIDCandidate(defaultKeyID) {
			return nil
		}
		key, err := kmsSvc.DescribeKey(context.TODO(), &kms.DescribeKeyInput{KeyId: &defaultKeyID})
		if err != nil {
			if ebsDefaultKMSKeyDescribeSkippable(err) {
				return nil
			}
			return awsDiscoveryError("the EBS default KMS key", err)
		}
		if key.KeyMetadata == nil {
			return nil
		}
		if resource, ok := newEBSDefaultKMSKeyResource(defaultKeyID, key.KeyMetadata.KeyManager); ok {
			g.Resources = append(g.Resources, resource)
		}
	}
	return nil
}

func (g *EbsGenerator) shouldLoadEBSResource(serviceNames ...string) bool {
	return selectsAWSResource(g.Filter, []string{"ebs_", "volume_attachment"}, serviceNames...)
}

func newEBSSnapshotResource(snapshot types.Snapshot) (terraformutils.Resource, bool) {
	if !ebsSnapshotImportable(snapshot) {
		return terraformutils.Resource{}, false
	}
	id := StringValue(snapshot.SnapshotId)
	return terraformutils.NewSimpleResource(
		id,
		ebsResourceName("snapshot", StringValue(snapshot.VolumeId), id),
		ebsSnapshotResourceType,
		"aws",
		ebsAllowEmptyValues,
	), true
}

func newEBSFastSnapshotRestoreResource(restore types.DescribeFastSnapshotRestoreSuccessItem) (terraformutils.Resource, bool) {
	if !ebsFastSnapshotRestoreImportable(restore) {
		return terraformutils.Resource{}, false
	}
	availabilityZone := StringValue(restore.AvailabilityZone)
	snapshotID := StringValue(restore.SnapshotId)
	importID := ebsFastSnapshotRestoreImportID(availabilityZone, snapshotID)
	return terraformutils.NewSimpleResource(
		importID,
		ebsResourceName("fast_snapshot_restore", availabilityZone, snapshotID),
		ebsFastSnapshotRestoreResourceType,
		"aws",
		ebsAllowEmptyValues,
	), true
}

func newEBSEncryptionByDefaultResource(enabled bool) (terraformutils.Resource, bool) {
	resource := terraformutils.NewResource(
		ebsEncryptionByDefaultImportID,
		ebsEncryptionByDefaultResourceName,
		ebsEncryptionByDefaultResourceType,
		"aws",
		map[string]string{
			"enabled": strconv.FormatBool(enabled),
		},
		ebsAllowEmptyValues,
		map[string]interface{}{},
	)
	setEBSPreserveIDAfterRefresh(&resource)
	return resource, true
}

func newEBSDefaultKMSKeyResource(keyARN string, keyManager kmstypes.KeyManagerType) (terraformutils.Resource, bool) {
	if !ebsDefaultKMSKeyImportable(keyARN, keyManager) {
		return terraformutils.Resource{}, false
	}
	resource := terraformutils.NewResource(
		keyARN,
		ebsResourceName("default_kms_key", keyARN),
		ebsDefaultKMSKeyResourceType,
		"aws",
		map[string]string{
			"key_arn": keyARN,
		},
		ebsAllowEmptyValues,
		map[string]interface{}{},
	)
	setEBSPreserveIDAfterRefresh(&resource)
	return resource, true
}

func ebsSnapshotImportable(snapshot types.Snapshot) bool {
	if StringValue(snapshot.SnapshotId) == "" {
		return false
	}
	if snapshot.State != types.SnapshotStateCompleted {
		return false
	}
	if StringValue(snapshot.VolumeId) == "" {
		return false
	}
	return snapshot.TransferType == ""
}

func ebsFastSnapshotRestoreImportable(restore types.DescribeFastSnapshotRestoreSuccessItem) bool {
	if StringValue(restore.AvailabilityZone) == "" || StringValue(restore.SnapshotId) == "" {
		return false
	}
	return restore.State == types.FastSnapshotRestoreStateCodeEnabled
}

func ebsDefaultKMSKeyIDCandidate(keyARN string) bool {
	if keyARN == "" {
		return false
	}
	return keyARN != "alias/aws/ebs" && !strings.HasSuffix(keyARN, ":alias/aws/ebs")
}

func ebsDefaultKMSKeyImportable(keyARN string, keyManager kmstypes.KeyManagerType) bool {
	return ebsDefaultKMSKeyIDCandidate(keyARN) && keyManager == kmstypes.KeyManagerTypeCustomer
}

func ebsDefaultKMSKeyDescribeSkippable(err error) bool {
	var notFound *kmstypes.NotFoundException
	if errors.As(err, &notFound) {
		return true
	}
	var apiErr smithy.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode() == "NotFoundException"
}

func ebsFastSnapshotRestoreImportID(availabilityZone, snapshotID string) string {
	if availabilityZone == "" || snapshotID == "" {
		return ""
	}
	return availabilityZone + ebsFastSnapshotRestoreImportIDSeparator + snapshotID
}

func setEBSPreserveIDAfterRefresh(resource *terraformutils.Resource) {
	if resource == nil || resource.InstanceState == nil {
		return
	}
	if resource.InstanceState.Meta == nil {
		resource.InstanceState.Meta = map[string]interface{}{}
	}
	resource.InstanceState.Meta[tfcompat.MetaKeyPreserveIDAfterRefresh] = true
}

func ebsResourceName(parts ...string) string {
	nameParts := make([]string, 0, len(parts)*2)
	for _, part := range parts {
		if part == "" {
			continue
		}
		nameParts = append(nameParts, strconv.Itoa(len(part)), part)
	}
	return strings.Join(nameParts, "_")
}
