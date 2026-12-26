// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	// The provider reads both resources by the full repository name, including
	// its namespace. A match does not establish management or policy content.
	name := lazyregexp.New(`^[a-z0-9]+(?:(?:[./]|_{1,2}|-+)[a-z0-9]+)*$`)
	Register("aws_ecr_repository", Capability{Service: "ecr", StateID: name, Fields: []string{"image_tag_mutability", "scan_on_push", "encryption_type", "kms_key"}})
	Register("aws_ecr_lifecycle_policy", Capability{Service: "ecr", StateID: name, Fields: []string{"rule_count"}})
}
