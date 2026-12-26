// SPDX-License-Identifier: Apache-2.0

package lazyregexp

import (
	"slices"
	"sync"
	"testing"
)

func TestConcurrentFirstUse(t *testing.T) {
	// Exercise production initialization, not the eager test path.
	eager := inTest
	inTest = false
	pattern := New(`^svc-([0-9]{1,12})$`)
	inTest = eager

	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 60 {
		wg.Go(func() {
			<-start
			switch i % 3 {
			case 0:
				if !pattern.MatchString("svc-123") || pattern.MatchString("svc-1234x") {
					t.Error("incorrect anchored match")
				}
			case 1:
				if got := pattern.FindStringSubmatch("svc-123"); !slices.Equal(got, []string{"svc-123", "123"}) {
					t.Errorf("submatches: %q", got)
				}
			case 2:
				if got := pattern.ReplaceAllString("svc-123", "group-$1"); got != "group-123" {
					t.Errorf("replacement: %q", got)
				}
			}
		})
	}
	close(start)
	wg.Wait()
}
