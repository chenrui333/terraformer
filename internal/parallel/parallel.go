// SPDX-License-Identifier: Apache-2.0

// Package parallel reads many objects with a few requests at a time.
package parallel

import (
	"context"

	"golang.org/x/sync/errgroup"
)

// Each returns one result per item, in item order, and runs at most limit reads. The first error cancels
// the remaining reads, and no read outlives the call.
func Each[T, R any](ctx context.Context, limit int, items []T, read func(context.Context, T) (R, error)) ([]R, error) {
	results := make([]R, len(items))
	group, readCtx := errgroup.WithContext(ctx)
	group.SetLimit(limit)
	for i, item := range items {
		if readCtx.Err() != nil {
			break
		}
		group.Go(func() error {
			if err := readCtx.Err(); err != nil {
				return err
			}
			var err error
			results[i], err = read(readCtx, item)
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}
