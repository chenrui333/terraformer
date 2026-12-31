// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	const partition = `arn:aws(?:-[a-z0-9]+)*:`
	const regionAccount = `[a-z0-9-]+:[0-9]{12}:`
	const uuid = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`
	const policy = partition + `iam::(?:[0-9]{12}|aws):policy/[A-Za-z0-9_+=,.@/-]+`
	register("aws_iam_policy", "iam", `^`+policy+`$`, "path attachment_count boundary_usage_count", global|importByID)
	for _, entity := range []string{"role", "user", "group"} {
		length := "64"
		if entity == "group" {
			length = "128"
		}
		pair := `^[a-zA-Z0-9_+=,.@-]{1,` + length + `}/` + policy + `$`
		register("aws_iam_"+entity+"_policy_attachment", "iam", pair, entity+" policy_arn", global)
	}
	register("aws_iam_instance_profile", "iam", `^[a-zA-Z0-9_+=,.@-]{1,128}$`, "path role", global|importByID)
	register("aws_iam_openid_connect_provider", "iam", `^`+partition+`iam::[0-9]{12}:oidc-provider/[A-Za-z0-9_.:/-]+$`, "", global)
	register("aws_kms_key", "kms", `^(?:`+uuid+`|mrk-[0-9a-f]{32})$`, "key_manager key_state key_spec key_usage multi_region multi_region_key_type origin", 0)
	register("aws_kms_alias", "kms", `^alias/[a-zA-Z0-9_/-]+$`, "target_key_id", 0)
	// Managed secrets reserve a ServiceID! prefix before the secret name.
	register("aws_secretsmanager_secret", "secretsmanager", `^`+partition+`secretsmanager:`+regionAccount+`secret:(?:[A-Za-z0-9-]+!)?[A-Za-z0-9/_+=.@-]+-[A-Za-z0-9]{6}$`, "rotation_enabled rotation_schedule kms_key_id", importByID)
	register("aws_ssm_parameter", "ssm", `^/?[a-zA-Z0-9_.-]+(?:/[a-zA-Z0-9_.-]+)*$`, "type tier key_id data_type", 0)
	register("aws_acm_certificate", "acm", `^`+partition+`acm:`+regionAccount+`certificate/`+uuid+`$`, "status type key_algorithm managed_by key_pair_origin in_use renewal_eligibility", 0)
}
