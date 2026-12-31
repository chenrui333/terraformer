// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	fs := `^fs-[0-9a-f]{8,40}$`
	register("aws_efs_file_system", "efs", fs, "encrypted performance_mode throughput_mode provisioned_throughput_mibps one_zone", importByID)
	register("aws_efs_access_point", "efs", `^fsap-[0-9a-f]{8,40}$`, "posix_user_enforced root_directory_restricted", importByID)
	register("aws_efs_mount_target", "efs", `^fsmt-[0-9a-f]{8,40}$`, "ip_address_type", 0)
	// The provider keys replication by source, not by the regional destination.
	register("aws_efs_replication_configuration", "efs", fs, "cross_region cross_account", 0)
}
