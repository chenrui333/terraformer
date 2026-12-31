// SPDX-License-Identifier: Apache-2.0

// Package apiwait has the two parts that waiting for an API needs everywhere.
// Each provider decides by itself what to repeat, how often and how long.
package apiwait

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// After reads the Retry-After header, which has seconds or a date.
func After(header http.Header) (time.Duration, bool) {
	value := strings.TrimSpace(header.Get("Retry-After"))
	if seconds, err := strconv.ParseUint(value, 10, 63); err == nil {
		if seconds > uint64(math.MaxInt64/time.Second) {
			return math.MaxInt64, true
		}
		return time.Duration(seconds) * time.Second, true
	}
	date, err := http.ParseTime(value)
	if err != nil {
		return 0, false
	}
	return max(0, date.Sub(Now(header))), true
}

// Now returns the time of the server that sent these headers, if it told. A
// wrong local clock must not change how long a wait until a server time is.
func Now(header http.Header) time.Time {
	if date, err := http.ParseTime(header.Get("Date")); err == nil {
		return date
	}
	return time.Now()
}

// Sleep returns early if the context ends.
func Sleep(ctx context.Context, wait time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
