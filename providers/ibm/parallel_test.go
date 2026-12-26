// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestReadEachBoundsWorkAndKeepsOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		items := make([]int, 5*maxParallelReads)
		for i := range items {
			items[i] = i
		}
		var running, peak atomic.Int64
		got, err := readEach(t.Context(), items, func(_ context.Context, i int) (int, error) {
			peak.Store(max(peak.Load(), running.Add(1)))
			defer running.Add(-1)
			// Later items finish first.
			time.Sleep(time.Duration(len(items)-i) * time.Second)
			return i, nil
		})
		if err != nil || !slices.Equal(got, items) || peak.Load() != maxParallelReads {
			t.Fatalf("got %v with %d parallel reads and error %v", got, peak.Load(), err)
		}
	})
}

func TestReadEachStopsAtFirstError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		failed := errors.New("denied")
		var started, running atomic.Int64
		got, err := readEach(t.Context(), make([]int, 100), func(ctx context.Context, _ int) (int, error) {
			running.Add(1)
			defer running.Add(-1)
			if started.Add(1) == 3 {
				time.Sleep(time.Second)
				return 0, failed
			}
			<-ctx.Done()
			return 0, ctx.Err()
		})
		if !errors.Is(err, failed) || got != nil || started.Load() != maxParallelReads || running.Load() != 0 {
			t.Fatalf("got %v, error %v, %d started and %d still running", got, err, started.Load(), running.Load())
		}
	})
}

func TestReadEachReportsInterrupt(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := readEach(ctx, []int{1}, func(context.Context, int) (int, error) {
		t.Error("started a read after the interrupt")
		return 0, nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
