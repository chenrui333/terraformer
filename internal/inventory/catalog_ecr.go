// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	// The provider reads both resources by the full repository name, including
	// its namespace. A match does not establish management or policy content.
	name := `^[a-z0-9]+(?:(?:[./]|_{1,2}|-+)[a-z0-9]+)*$`
	register("aws_ecr_repository", "ecr", name, "image_tag_mutability scan_on_push encryption_type kms_key", 0)
	register("aws_ecr_lifecycle_policy", "ecr", name, "rule_count", 0)
}
