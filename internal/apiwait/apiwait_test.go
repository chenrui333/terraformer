// SPDX-License-Identifier: Apache-2.0

package apiwait

import (
	"context"
	"errors"
	"math"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		date := func(at time.Time) string { return at.UTC().Format(http.TimeFormat) }
		for _, tt := range []struct {
			name, after, server string
			want                time.Duration
			ok                  bool
		}{
			{name: "missing"},
			{name: "seconds", after: "7", want: 7 * time.Second, ok: true},
			{name: "zero", after: "0", ok: true},
			{name: "negative", after: "-1"},
			{name: "text", after: "soon"},
			{name: "longer than a duration", after: "9223372036854775807", want: math.MaxInt64, ok: true},
			{name: "date", after: date(now.Add(time.Minute)), want: time.Minute, ok: true},
			{name: "past date", after: date(now.Add(-time.Minute)), ok: true},
			{name: "date with another server clock", after: date(now.Add(time.Hour + time.Minute)), server: date(now.Add(time.Hour)), want: time.Minute, ok: true},
		} {
			header := http.Header{}
			if tt.after != "" {
				header.Set("Retry-After", tt.after)
			}
			if tt.server != "" {
				header.Set("Date", tt.server)
			}
			if got, ok := After(header); got != tt.want || ok != tt.ok {
				t.Errorf("%s: got %s and %t, want %s and %t", tt.name, got, ok, tt.want, tt.ok)
			}
		}
	})
}

func TestSleepEndsWithTheContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		if err := Sleep(t.Context(), time.Hour); err != nil || time.Since(start) != time.Hour {
			t.Errorf("slept %s: %v", time.Since(start), err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Minute, cancel)
		start = time.Now()
		if err := Sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) || time.Since(start) != time.Minute {
			t.Errorf("stopped after %s: %v", time.Since(start), err)
		}
	})
}
