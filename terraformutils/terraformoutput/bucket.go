// SPDX-License-Identifier: Apache-2.0
package terraformoutput

import (
	"errors"
	"path"
	"strings"
)

var errLocalOnly = errors.New("bucket state unavailable in a local-only build; rebuild without tfm_local to enable GCS")

type BucketState struct {
	Name string
}

// BucketName is the canonical name for ownership, backend configuration and GCS.
func (b BucketState) BucketName() string { return strings.TrimPrefix(b.Name, "gs://") }

// BackendConfig is shared by the GCS backend and terraform_remote_state.config.
func (b BucketState) BackendConfig(path string) map[string]interface{} {
	return map[string]interface{}{
		"bucket": b.BucketName(),
		"prefix": b.BucketPrefix(path),
	}
}

func (b BucketState) BucketGetTfData(path string) interface{} {
	return map[string]interface{}{
		"terraform": map[string]interface{}{
			"backend": map[string]interface{}{"gcs": b.BackendConfig(path)},
		},
	}
}

// Terraform's GCS backend strips leading slashes and joins workspace names
// with path.Join. Use that same prefix for listing, publication and recovery.
func (b BucketState) BucketPrefix(dir string) string {
	prefix := path.Clean(strings.TrimLeft(dir, "/"))
	if prefix == "." {
		return ""
	}
	return prefix
}
