// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	fs := lazyregexp.New(`^fs-[0-9a-f]{8,40}$`)
	Register("aws_efs_file_system", Capability{Service: "efs", Fields: []string{"encrypted", "performance_mode", "throughput_mode", "provisioned_throughput_mibps", "one_zone"}, StateID: fs, ImportByID: true})
	Register("aws_efs_access_point", Capability{Service: "efs", Fields: []string{"posix_user_enforced", "root_directory_restricted"}, StateID: lazyregexp.New(`^fsap-[0-9a-f]{8,40}$`)})
	Register("aws_efs_mount_target", Capability{Service: "efs", Fields: []string{"ip_address_type"}, StateID: lazyregexp.New(`^fsmt-[0-9a-f]{8,40}$`)})
	// The provider keys replication by source, not by the regional destination.
	Register("aws_efs_replication_configuration", Capability{Service: "efs", Fields: []string{"cross_region", "cross_account"}, StateID: fs})
}
