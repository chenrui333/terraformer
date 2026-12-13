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

func (BucketState) prepareRecovery(context.Context, []*transaction) (io.Closer, error) {
	return nil, errLocalOnly
}

func (*remoteState) upload(context.Context, *transaction) error   { return errLocalOnly }
func (*remoteState) rollback(context.Context, *transaction) error { return errLocalOnly }
