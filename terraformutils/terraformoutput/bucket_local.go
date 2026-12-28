//go:build tfm_local

// SPDX-License-Identifier: Apache-2.0
package terraformoutput

import (
	"context"
	"encoding/json"
	"io"
)

// Preserve the presence of a remote journal without interpreting GCS state.
type remoteState struct{ json.RawMessage }

const bucketEnabled = false

func (BucketState) prepare(context.Context, []*transaction) (io.Closer, error) {
	return nil, errLocalOnly
}

func (BucketState) check(context.Context, []string, []string) error { return errLocalOnly }

func (BucketState) prepareRecovery(context.Context, []*transaction) (io.Closer, error) {
	return nil, errLocalOnly
}

func (remote *remoteState) started() bool {
	var progress struct {
		Attempt *string `json:"attempt"`
		Written *int64  `json:"written_generation"`
	}
	err := json.Unmarshal(remote.RawMessage, &progress)
	return err != nil || progress.Attempt == nil || *progress.Attempt != "" || progress.Written == nil || *progress.Written != 0
}

func (*remoteState) upload(context.Context, *transaction) error   { return errLocalOnly }
func (*remoteState) rollback(context.Context, *transaction) error { return errLocalOnly }
