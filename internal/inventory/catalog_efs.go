// SPDX-License-Identifier: Apache-2.0

package inventory

import "regexp"

func init() {
	fs := regexp.MustCompile(`^fs-[0-9a-f]{8,40}$`)
	Register("aws_efs_file_system", Capability{Service: "efs", StateID: fs, ImportByID: true})
	Register("aws_efs_access_point", Capability{Service: "efs", StateID: regexp.MustCompile(`^fsap-[0-9a-f]{8,40}$`)})
	Register("aws_efs_mount_target", Capability{Service: "efs", StateID: regexp.MustCompile(`^fsmt-[0-9a-f]{8,40}$`)})
	// The provider keys replication by source, not by the regional destination.
	Register("aws_efs_replication_configuration", Capability{Service: "efs", StateID: fs})
}
