// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"context"

	"golang.org/x/sync/errgroup"
)

// Accounts can hold thousands of tools or instance groups. Read only a few
// details at once so that a large account does not exhaust its rate limit.
const maxParallelReads = 8

// readEach returns one result per item, in item order. The first error cancels
// the remaining reads, and no read outlives the call.
func readEach[T, R any](ctx context.Context, items []T, read func(context.Context, T) (R, error)) ([]R, error) {
	results := make([]R, len(items))
	group, readCtx := errgroup.WithContext(ctx)
	group.SetLimit(maxParallelReads)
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
