// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	registerInventory("aws_instance", "ec2:DescribeInstances", inventoryInstances)
	registerInventory("aws_ebs_volume", "ec2:DescribeVolumes", inventoryVolumes)
	registerInventory("aws_ebs_snapshot", "ec2:DescribeSnapshots", inventorySnapshots)
	registerInventory("aws_network_interface", "ec2:DescribeNetworkInterfaces", inventoryInterfaces)
	registerInventory("aws_placement_group", "ec2:DescribePlacementGroups", inventoryPlacementGroups)
	registerInventory("aws_launch_configuration", "autoscaling:DescribeLaunchConfigurations", inventoryLaunchConfigurations)
}

func operated(o *ec2types.OperatorResponse) bool { return o != nil && aws.ToBool(o.Managed) }

// networkNotReady keeps an object that is not usable, without an owner.
func networkNotReady(r *inventory.Resource, ready bool) {
	if !ready && r.Ownership == "account" {
		r.Ownership, r.Evidence = "unknown", []string{"not-active"}
	}
}

func inventoryInstances(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{NextToken: token, IncludeManagedResources: aws.Bool(true)})
		if err != nil {
			return nil, err
		}
		if p.Reservations == nil {
			return nil, errComputeMetadata
		}
		for _, reservation := range p.Reservations {
			if reservation.Instances == nil {
				return nil, errComputeMetadata
			}
			for i := range reservation.Instances {
				v := &reservation.Instances[i]
				if v.State == nil || !seen.first(aws.ToString(v.InstanceId)) {
					c.Status = inventory.Incomplete
					continue
				}
				// EC2 lists a terminated instance for a while. The provider does not.
				if v.State.Name == ec2types.InstanceStateNameTerminated {
					continue
				}
				fields := map[string]string{"instance_type": string(v.InstanceType)}
				r := networkItem(c, account, aws.ToString(v.InstanceId), aws.ToString(reservation.OwnerId), operated(v.Operator), fields)
				if r == nil {
					continue
				}
				instanceFields(fields, v)
				r.VetControllers(ec2TagMap(v.Tags))
				networkNotReady(r, v.State.Name != ec2types.InstanceStateNameShuttingDown)
				if r.Ownership == "external" {
					continue
				}
				dataLink(r, "vpc", "aws_vpc", aws.ToString(v.VpcId))
				dataLink(r, "subnet", "aws_subnet", aws.ToString(v.SubnetId))
				for _, group := range v.SecurityGroups {
					dataLink(r, "security-group", "aws_security_group", aws.ToString(group.GroupId))
				}
				for _, device := range v.BlockDeviceMappings {
					if device.Ebs != nil {
						dataLink(r, "volume", "aws_ebs_volume", aws.ToString(device.Ebs.VolumeId))
					}
				}
				for i := range v.NetworkInterfaces {
					dataLink(r, "network-interface", "aws_network_interface", aws.ToString(v.NetworkInterfaces[i].NetworkInterfaceId))
				}
				if v.Placement != nil {
					dataLink(r, "placement-group", "aws_placement_group", aws.ToString(v.Placement.GroupName))
				}
			}
		}
		return p.NextToken, nil
	})
}

func instanceFields(fields map[string]string, v *ec2types.Instance) {
	inventory.SetOptional(fields, "instance_lifecycle", string(v.InstanceLifecycle), true)
	dataBool(fields, "ebs_optimized", v.EbsOptimized)
	dataBool(fields, "source_dest_check", v.SourceDestCheck)
	if v.Placement != nil {
		inventory.SetOptional(fields, "tenancy", string(v.Placement.Tenancy), false)
	}
	if v.Monitoring != nil && v.Monitoring.State != "" {
		fields["monitoring"] = strconv.FormatBool(v.Monitoring.State == ec2types.MonitoringStateEnabled || v.Monitoring.State == ec2types.MonitoringStatePending)
	}
	if v.HibernationOptions != nil {
		dataBool(fields, "hibernation", v.HibernationOptions.Configured)
	}
	if v.CpuOptions != nil {
		dataInt(fields, "cpu_core_count", v.CpuOptions.CoreCount, false)
		dataInt(fields, "cpu_threads_per_core", v.CpuOptions.ThreadsPerCore, false)
	}
	if o := v.MetadataOptions; o != nil {
		inventory.SetOptional(fields, "http_endpoint", string(o.HttpEndpoint), false)
		inventory.SetOptional(fields, "http_tokens", string(o.HttpTokens), false)
		inventory.SetOptional(fields, "instance_metadata_tags", string(o.InstanceMetadataTags), false)
		dataInt(fields, "http_put_response_hop_limit", o.HttpPutResponseHopLimit, false)
	}
}

func inventoryVolumes(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{NextToken: token, IncludeManagedResources: aws.Bool(true)})
		if err != nil {
			return nil, err
		}
		if p.Volumes == nil {
			return nil, errComputeMetadata
		}
		for i := range p.Volumes {
			v := &p.Volumes[i]
			if v.State == ec2types.VolumeStateDeleted {
				continue
			}
			if !seen.first(aws.ToString(v.VolumeId)) {
				return nil, errComputeMetadata
			}
			fields := map[string]string{}
			r := networkItem(c, account, aws.ToString(v.VolumeId), aws.ToString(v.OwnerId), operated(v.Operator), fields)
			if r == nil {
				continue
			}
			inventory.SetOptional(fields, "type", string(v.VolumeType), false)
			// Accounts can use different names for one zone, but not another ID.
			inventory.SetOptional(fields, "availability_zone_id", aws.ToString(v.AvailabilityZoneId), false)
			dataInt(fields, "size", v.Size, false)
			// EC2 derives the IOPS of a gp2 volume from its size.
			derived := v.VolumeType == ec2types.VolumeTypeGp2
			if derived {
				fields["iops"] = inventory.NotSet
			} else {
				dataInt(fields, "iops", v.Iops, v.VolumeType != "")
			}
			dataInt(fields, "throughput", v.Throughput, v.VolumeType != "" && v.VolumeType != ec2types.VolumeTypeGp3)
			dataBool(fields, "encrypted", v.Encrypted)
			dataBool(fields, "multi_attach_enabled", v.MultiAttachEnabled)
			r.VetControllers(ec2TagMap(v.Tags))
			networkNotReady(r, v.State == ec2types.VolumeStateAvailable || v.State == ec2types.VolumeStateInUse)
			if r.Ownership != "external" {
				dataLink(r, "snapshot", "aws_ebs_snapshot", aws.ToString(v.SnapshotId))
				dataKey(r, "encryption-key", v.KmsKeyId)
			}
		}
		return p.NextToken, nil
	})
}

func inventorySnapshots(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeSnapshots(ctx, &ec2.DescribeSnapshotsInput{NextToken: token, OwnerIds: []string{"self"}})
		if err != nil {
			return nil, err
		}
		if p.Snapshots == nil {
			return nil, errComputeMetadata
		}
		for i := range p.Snapshots {
			v := &p.Snapshots[i]
			if !seen.first(aws.ToString(v.SnapshotId)) {
				return nil, errComputeMetadata
			}
			fields := map[string]string{}
			r := networkItem(c, account, aws.ToString(v.SnapshotId), aws.ToString(v.OwnerId), false, fields)
			if r == nil {
				continue
			}
			dataInt(fields, "volume_size", v.VolumeSize, false)
			dataBool(fields, "encrypted", v.Encrypted)
			inventory.SetOptional(fields, "storage_tier", string(v.StorageTier), false)
			r.VetControllers(ec2TagMap(v.Tags))
			networkNotReady(r, v.State == ec2types.SnapshotStateCompleted)
			// A copied snapshot names a volume that never existed.
			if volume := aws.ToString(v.VolumeId); r.Ownership != "external" && volume != "vol-ffffffff" {
				dataLink(r, "source-volume", "aws_ebs_volume", volume)
			}
			if r.Ownership != "external" {
				dataKey(r, "encryption-key", v.KmsKeyId)
			}
		}
		return p.NextToken, nil
	})
}

func inventoryInterfaces(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeNetworkInterfaces(ctx, &ec2.DescribeNetworkInterfacesInput{NextToken: token, IncludeManagedResources: aws.Bool(true)})
		if err != nil {
			return nil, err
		}
		if p.NetworkInterfaces == nil {
			return nil, errComputeMetadata
		}
		for i := range p.NetworkInterfaces {
			v := &p.NetworkInterfaces[i]
			if !seen.first(aws.ToString(v.NetworkInterfaceId)) {
				return nil, errComputeMetadata
			}
			fields := map[string]string{"private_ip_count": strconv.Itoa(len(v.PrivateIpAddresses)), "ipv6_address_count": strconv.Itoa(len(v.Ipv6Addresses))}
			r := networkItem(c, account, aws.ToString(v.NetworkInterfaceId), aws.ToString(v.OwnerId), aws.ToBool(v.RequesterManaged) || operated(v.Operator), fields)
			if r == nil {
				continue
			}
			inventory.SetOptional(fields, "interface_type", string(v.InterfaceType), false)
			dataBool(fields, "source_dest_check", v.SourceDestCheck)
			r.VetControllers(ec2TagMap(v.TagSet))
			dataLink(r, "vpc", "aws_vpc", aws.ToString(v.VpcId))
			dataLink(r, "subnet", "aws_subnet", aws.ToString(v.SubnetId))
			for _, group := range v.Groups {
				dataLink(r, "security-group", "aws_security_group", aws.ToString(group.GroupId))
			}
		}
		return p.NextToken, nil
	})
}

func inventoryPlacementGroups(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	p, err := (*ec2SDKReader)(ec2.NewFromConfig(cfg)).DescribePlacementGroups(ctx, &ec2.DescribePlacementGroupsInput{})
	if err != nil {
		return err
	}
	if p.PlacementGroups == nil {
		return errComputeMetadata
	}
	s := dataScope{c, cfg.Region, account}
	seen := computeSeen{}
	for i := range p.PlacementGroups {
		v := &p.PlacementGroups[i]
		name := aws.ToString(v.GroupName)
		if !computeID(c.Type, name) || !seen.first(name) {
			return errComputeMetadata
		}
		fields := map[string]string{}
		inventory.SetOptional(fields, "strategy", string(v.Strategy), false)
		dataInt(fields, "partition_count", v.PartitionCount, v.Strategy != "" && v.Strategy != ec2types.PlacementStrategyPartition)
		inventory.SetOptional(fields, "spread_level", string(v.SpreadLevel), v.Strategy != "" && v.Strategy != ec2types.PlacementStrategySpread)
		r := s.observe(name, v.GroupArn, "ec2", "placement-group/"+name, v.State == ec2types.PlacementGroupStateAvailable, fields)
		if operated(v.Operator) {
			dataServiceOwned(r)
		}
		r.VetControllers(ec2TagMap(v.Tags))
	}
	return nil
}

func inventoryLaunchConfigurations(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := (*autoscalingSDKReader)(autoscaling.NewFromConfig(cfg))
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		p, err := client.DescribeLaunchConfigurations(ctx, &autoscaling.DescribeLaunchConfigurationsInput{NextToken: token})
		if err != nil {
			return nil, err
		}
		if p.LaunchConfigurations == nil {
			return nil, errComputeMetadata
		}
		for i := range p.LaunchConfigurations {
			// The list also returns user data. Never copy it.
			v := &p.LaunchConfigurations[i]
			name := aws.ToString(v.LaunchConfigurationName)
			resource := computeARN(aws.ToString(v.LaunchConfigurationARN), "autoscaling", cfg.Region, account)
			if !computeID(c.Type, name) || !seen.first(name) || !strings.HasPrefix(resource, "launchConfiguration:") || !strings.HasSuffix(resource, ":launchConfigurationName/"+name) {
				return nil, errComputeMetadata
			}
			fields := map[string]string{"instance_type": aws.ToString(v.InstanceType)}
			dataBool(fields, "ebs_optimized", v.EbsOptimized)
			if v.AssociatePublicIpAddress == nil {
				fields["associate_public_ip_address"] = inventory.NotSet // The subnet decides.
			}
			dataBool(fields, "associate_public_ip_address", v.AssociatePublicIpAddress)
			if v.InstanceMonitoring != nil {
				dataBool(fields, "enable_monitoring", v.InstanceMonitoring.Enabled)
			}
			inventory.SetOptional(fields, "placement_tenancy", aws.ToString(v.PlacementTenancy), true)
			inventory.SetOptional(fields, "spot_price", aws.ToString(v.SpotPrice), true)
			if o := v.MetadataOptions; o != nil {
				inventory.SetOptional(fields, "http_endpoint", string(o.HttpEndpoint), false)
				inventory.SetOptional(fields, "http_tokens", string(o.HttpTokens), false)
				dataInt(fields, "http_put_response_hop_limit", o.HttpPutResponseHopLimit, false)
			}
			r := addObservation(c, account, name, name, account, false, fields)
			for _, id := range v.SecurityGroups {
				if strings.HasPrefix(id, "sg-") {
					dataLink(r, "security-group", "aws_security_group", id)
				}
			}
		}
		return p.NextToken, nil
	})
}
