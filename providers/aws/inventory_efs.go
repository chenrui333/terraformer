// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/efs"
	"github.com/aws/aws-sdk-go-v2/service/efs/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory(efsFileSystemResourceType, "elasticfilesystem:DescribeFileSystems", readEFSInventory)
	registerInventory(efsAccessPointResourceType, "elasticfilesystem:DescribeAccessPoints", readEFSInventory)
	// The first request enumerates parents. A denied child makes the scan partial.
	registerInventory(efsMountTargetResourceType, "elasticfilesystem:DescribeFileSystems", readEFSInventory)
	registerInventory(efsReplicationConfigurationResourceType, "elasticfilesystem:DescribeReplicationConfigurations", readEFSInventory)
}

type efsInventory struct {
	dataScope
	client *efs.Client
	seen   map[string]bool
}

func readEFSInventory(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	s := efsInventory{dataScope{c, cfg.Region, account}, efs.NewFromConfig(cfg), make(map[string]bool)}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		switch c.Type {
		case efsAccessPointResourceType:
			page, err := s.client.DescribeAccessPoints(ctx, &efs.DescribeAccessPointsInput{NextToken: token})
			if err != nil {
				return nil, err
			}
			if page.AccessPoints == nil {
				return nil, errDataShape
			}
			for _, ap := range page.AccessPoints {
				id, fs := aws.ToString(ap.AccessPointId), aws.ToString(ap.FileSystemId)
				owner := aws.ToString(ap.OwnerId)
				if !identityID(efsFileSystemResourceType, fs) || !s.validARN(ap.AccessPointArn, "access-point/"+id, owner) {
					c.Status = inventory.Incomplete
					continue
				}
				// Paths and POSIX IDs stay out. An access point without a user
				// passes through the client's own identity.
				fields := map[string]string{"posix_user_enforced": strconv.FormatBool(ap.PosixUser != nil)}
				if root := ap.RootDirectory; root != nil && aws.ToString(root.Path) != "" {
					fields["root_directory_restricted"] = strconv.FormatBool(*root.Path != "/")
				}
				r := s.item(id, owner, ap.LifeCycleState == types.LifeCycleStateAvailable, fields)
				r.VetControllers(efsTagMap(ap.Tags))
				if r != nil && owner != "" {
					networkLink(r, "file-system", efsFileSystemResourceType, fs, owner)
				}
			}
			return page.NextToken, nil
		case efsReplicationConfigurationResourceType:
			page, err := s.client.DescribeReplicationConfigurations(ctx, &efs.DescribeReplicationConfigurationsInput{NextToken: token})
			if err != nil {
				return nil, err
			}
			if page.Replications == nil {
				return nil, errDataShape
			}
			for i := range page.Replications {
				s.replication(&page.Replications[i])
			}
			return page.NextToken, nil
		default:
			page, err := s.client.DescribeFileSystems(ctx, &efs.DescribeFileSystemsInput{Marker: token})
			if err != nil {
				return nil, err
			}
			if page.FileSystems == nil {
				return nil, errDataShape
			}
			for i := range page.FileSystems {
				if err := s.fileSystem(ctx, &page.FileSystems[i]); err != nil {
					return nil, err
				}
			}
			return page.NextMarker, nil
		}
	})
}

func (s efsInventory) validARN(raw *string, resource, owner string) bool {
	if raw == nil {
		return true
	}
	a, err := arn.Parse(*raw)
	return err == nil && a.Service == "elasticfilesystem" && a.Partition == inventory.AWSPartition(s.region) && a.Region == s.region &&
		a.Resource == resource && validDataAccount(a.AccountID) && (owner == "" || owner == a.AccountID)
}

func (s efsInventory) item(id, owner string, active bool, fields map[string]string) *inventory.Resource {
	if s.seen[id] || owner != "" && !validDataAccount(owner) {
		s.c.Status = inventory.Incomplete
		return nil
	}
	r := networkItem(s.c, s.account, id, owner, false, fields)
	if r != nil {
		s.seen[id] = true
		networkActive(r, active)
	}
	return r
}

func (s efsInventory) fileSystem(ctx context.Context, fs *types.FileSystemDescription) error {
	id, owner := aws.ToString(fs.FileSystemId), aws.ToString(fs.OwnerId)
	if !identityID(efsFileSystemResourceType, id) || !s.validARN(fs.FileSystemArn, "file-system/"+id, owner) {
		s.c.Status = inventory.Incomplete
		return nil
	}
	if s.c.Type == efsMountTargetResourceType {
		if owner != s.account || s.seen[id] {
			s.c.Status = inventory.Incomplete
			return nil
		}
		s.seen[id] = true
		return s.mountTargets(ctx, id)
	}
	replica := fs.FileSystemProtection != nil && fs.FileSystemProtection.ReplicationOverwriteProtection == types.ReplicationOverwriteProtectionReplicating
	// Only One Zone file systems report a zone. Its name is not comparable.
	fields := map[string]string{"one_zone": strconv.FormatBool(fs.AvailabilityZoneName != nil || fs.AvailabilityZoneId != nil)}
	dataBool(fields, "encrypted", fs.Encrypted)
	inventory.SetOptional(fields, "performance_mode", string(fs.PerformanceMode), false)
	inventory.SetOptional(fields, "throughput_mode", string(fs.ThroughputMode), false)
	dataFloat(fields, "provisioned_throughput_mibps", fs.ProvisionedThroughputInMibps, fs.ThroughputMode != "" && fs.ThroughputMode != types.ThroughputModeProvisioned)
	r := s.item(id, owner, !replica && fs.LifeCycleState == types.LifeCycleStateAvailable, fields)
	r.VetControllers(efsTagMap(fs.Tags))
	if r != nil && fs.KmsKeyId != nil {
		key, err := arn.Parse(*fs.KmsKeyId)
		if err == nil && key.Region == s.region && strings.HasPrefix(key.Resource, "key/") {
			dataKey(r, "encryption-key", fs.KmsKeyId)
		}
	}
	return nil
}

func efsTagMap(list []types.Tag) map[string]string {
	return tagMap(list, func(t *types.Tag) (*string, *string) { return t.Key, t.Value })
}

func (s efsInventory) mountTargets(ctx context.Context, fs string) error {
	err := inventoryPages(ctx, s.c, func(marker *string) (*string, error) {
		page, err := s.client.DescribeMountTargets(ctx, &efs.DescribeMountTargetsInput{FileSystemId: &fs, Marker: marker})
		if err != nil {
			return nil, err
		}
		if page.MountTargets == nil {
			return nil, errDataShape
		}
		for _, m := range page.MountTargets {
			owner, subnet, vpc := aws.ToString(m.OwnerId), aws.ToString(m.SubnetId), aws.ToString(m.VpcId)
			if aws.ToString(m.FileSystemId) != fs || owner != "" && owner != s.account || !identityID("aws_subnet", subnet) || vpc != "" && !identityID("aws_vpc", vpc) {
				s.c.Status = inventory.Incomplete
				continue
			}
			fields := map[string]string{}
			switch v4, v6 := aws.ToString(m.IpAddress) != "", aws.ToString(m.Ipv6Address) != ""; {
			case v4 && v6:
				fields["ip_address_type"] = string(types.IpAddressTypeDualStack)
			case v4:
				fields["ip_address_type"] = string(types.IpAddressTypeIpv4Only)
			case v6:
				fields["ip_address_type"] = string(types.IpAddressTypeIpv6Only)
			}
			r := s.item(aws.ToString(m.MountTargetId), owner, m.LifeCycleState == types.LifeCycleStateAvailable, fields)
			if r != nil {
				networkLink(r, "file-system", efsFileSystemResourceType, fs, s.account)
				dataLink(r, "subnet", "aws_subnet", subnet)
				dataLink(r, "vpc", "aws_vpc", vpc)
			}
		}
		return page.NextMarker, nil
	})
	if err != nil {
		return sharedChildError(s.c, err)
	}
	return nil
}

func (s efsInventory) replication(rep *types.ReplicationConfigurationDescription) {
	// EFS can return the same relationship at both ends. Never project a
	// remote source into the destination region's state namespace.
	region := aws.ToString(rep.SourceFileSystemRegion)
	partition := inventory.AWSPartition(s.region)
	if inventory.AWSPartition(region) != partition {
		s.c.Status = inventory.Incomplete
		return
	}
	if region != s.region {
		return
	}
	id := aws.ToString(rep.SourceFileSystemId)
	owner := aws.ToString(rep.SourceFileSystemOwnerId)
	if rep.SourceFileSystemArn == nil || !s.validARN(rep.SourceFileSystemArn, "file-system/"+id, owner) {
		s.c.Status = inventory.Incomplete
		return
	}
	source, _ := arn.Parse(*rep.SourceFileSystemArn)
	active := len(rep.Destinations) == 1 && rep.Destinations[0].Status == types.ReplicationStatusEnabled
	fields := map[string]string{}
	r := s.item(id, source.AccountID, active, fields)
	if r == nil {
		return
	}
	networkLink(r, "source", efsFileSystemResourceType, id, source.AccountID)
	if len(rep.Destinations) != 1 {
		s.c.Status = inventory.Incomplete
		return
	}
	d := &rep.Destinations[0]
	dest, account, region := aws.ToString(d.FileSystemId), aws.ToString(d.OwnerId), aws.ToString(d.Region)
	if !identityID(efsFileSystemResourceType, dest) || !validDataAccount(account) || inventory.AWSPartition(region) != partition {
		s.c.Status = inventory.Incomplete
		return
	}
	fields["cross_region"] = strconv.FormatBool(region != s.region)
	fields["cross_account"] = strconv.FormatBool(account != source.AccountID)
	r.Links = append(r.Links, inventory.Link{Type: efsFileSystemResourceType, Relation: "destination", ID: dest, Account: account, Region: region})
	if role, err := arn.Parse(aws.ToString(d.RoleArn)); err == nil && role.AccountID == source.AccountID {
		if name := identityRoleName(role, partition); name != "" {
			r.Links = append(r.Links, inventory.Link{Type: "aws_iam_role", Relation: "replication-role", ID: name, Account: role.AccountID, Region: "global"})
		}
	}
}
