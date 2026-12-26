// SPDX-License-Identifier: Apache-2.0

package inventory

import "regexp"

func init() {
	const partition = `arn:aws(?:-[a-z0-9]+)*:`
	const regionAccount = `[a-z0-9-]+:[0-9]{12}:`
	const uuid = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`
	const policy = partition + `iam::(?:[0-9]{12}|aws):policy/[A-Za-z0-9_+=,.@/-]+`
	Register("aws_iam_policy", Capability{Service: "iam", Global: true, Fields: []string{"path", "attachment_count", "boundary_usage_count"}, StateID: regexp.MustCompile(`^` + policy + `$`), ImportByID: true})
	for _, entity := range []string{"role", "user", "group"} {
		length := "64"
		if entity == "group" {
			length = "128"
		}
		pair := regexp.MustCompile(`^[a-zA-Z0-9_+=,.@-]{1,` + length + `}/` + policy + `$`)
		Register("aws_iam_"+entity+"_policy_attachment", Capability{Service: "iam", Global: true, Fields: []string{entity, "policy_arn"}, StateID: pair})
	}
	Register("aws_iam_instance_profile", Capability{Service: "iam", Global: true, Fields: []string{"path", "role"}, StateID: regexp.MustCompile(`^[a-zA-Z0-9_+=,.@-]{1,128}$`), ImportByID: true})
	Register("aws_iam_openid_connect_provider", Capability{Service: "iam", Global: true, StateID: regexp.MustCompile(`^` + partition + `iam::[0-9]{12}:oidc-provider/[A-Za-z0-9_.:/-]+$`)})
	Register("aws_kms_key", Capability{Service: "kms", Fields: []string{"key_manager", "key_state", "key_spec", "key_usage", "multi_region", "multi_region_key_type", "origin"}, StateID: regexp.MustCompile(`^(?:` + uuid + `|mrk-[0-9a-f]{32})$`)})
	Register("aws_kms_alias", Capability{Service: "kms", Fields: []string{"target_key_id"}, StateID: regexp.MustCompile(`^alias/[a-zA-Z0-9_/-]+$`), ImportByID: true})
	// Managed secrets reserve a ServiceID! prefix before the secret name.
	Register("aws_secretsmanager_secret", Capability{Service: "secretsmanager", Fields: []string{"rotation_enabled", "rotation_schedule", "kms_key_id"}, StateID: regexp.MustCompile(`^` + partition + `secretsmanager:` + regionAccount + `secret:(?:[A-Za-z0-9-]+!)?[A-Za-z0-9/_+=.@-]+-[A-Za-z0-9]{6}$`), ImportByID: true})
	Register("aws_ssm_parameter", Capability{Service: "ssm", Fields: []string{"type", "tier", "key_id", "data_type"}, StateID: regexp.MustCompile(`^/?[a-zA-Z0-9_.-]+(?:/[a-zA-Z0-9_.-]+)*$`)})
	Register("aws_acm_certificate", Capability{Service: "acm", Fields: []string{"status", "type", "key_algorithm", "managed_by", "key_pair_origin", "in_use", "renewal_eligibility"}, StateID: regexp.MustCompile(`^` + partition + `acm:` + regionAccount + `certificate/` + uuid + `$`)})
}
