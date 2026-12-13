// SPDX-License-Identifier: Apache-2.0
package terraformoutput

import (
	"context"
	"strings"

	"cloud.google.com/go/storage"
)

type BucketState struct {
	Name string
}

// BackendConfig is shared by the GCS backend and terraform_remote_state.config.
func (b BucketState) BackendConfig(path string) map[string]interface{} {
	return map[string]interface{}{
		"bucket": strings.TrimPrefix(b.Name, "gs://"),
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

func (b BucketState) BucketPrefix(path string) string {
	return strings.TrimSuffix(path, "/")
}

func (b BucketState) BucketUpload(path string, file []byte) error {
	ctx := context.Background()
	client, err := storage.NewClient(ctx)
	if err != nil {
		return err
	}
	name := strings.ReplaceAll(b.Name, "gs://", "")
	wc := client.Bucket(name).Object(b.BucketPrefix(path) + "/default.tfstate").NewWriter(ctx)
	if _, err = wc.Write(file); err != nil {
		return err
	}
	if err := wc.Close(); err != nil {
		return err
	}
	return nil
}
