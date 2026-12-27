// SPDX-License-Identifier: Apache-2.0

package importreport

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type ErrorCategory string

const (
	CategoryAuth      ErrorCategory = "auth"
	CategoryAPI       ErrorCategory = "api"
	CategoryPanic     ErrorCategory = "panic"
	CategoryRateLimit ErrorCategory = "rate_limit"
	CategoryEmpty     ErrorCategory = "empty"
	CategoryConvert   ErrorCategory = "convert"
	CategoryUnknown   ErrorCategory = "unknown"
)

type Status string

const (
	StatusSuccess Status = "success"
	StatusFailed  Status = "failed"
	StatusSkipped Status = "skipped"
	StatusEmpty   Status = "empty"
	StatusPanic   Status = "panic"
)

type ResourceEvent struct {
	Service      string        `json:"service"`
	ResourceType string        `json:"resource_type,omitempty"`
	ResourceID   string        `json:"resource_id,omitempty"`
	Status       Status        `json:"status"`
	Error        string        `json:"error,omitempty"`
	Category     ErrorCategory `json:"category,omitempty"`
	DurationMs   int64         `json:"duration_ms,omitempty"`

	// Only the outcome uses the reason. If it is empty, the outcome derives
	// one from the category.
	Reason Reason `json:"-"`
	// Object identifies the resource in this process. Until names are final,
	// several objects can have the same ResourceID.
	Object any `json:"-"`
	// FailScope recorded the event. It does not belong to a service.
	wholeScope bool
}

type Summary struct {
	DurationMs       int64           `json:"duration_ms"`
	ServicesSuccess  int             `json:"services_success"`
	ServicesFailed   int             `json:"services_failed"`
	ServicesSkipped  int             `json:"services_skipped"`
	ResourcesImport  int             `json:"resources_imported"`
	ResourcesFailed  int             `json:"resources_failed"`
	ResourcesPanic   int             `json:"resources_panic"`
	ResourcesSkipped int             `json:"resources_skipped"`
	Failures         []ResourceEvent `json:"failures,omitempty"`
	Skipped          []ResourceEvent `json:"skipped,omitempty"`
}

type Report struct {
	mu         sync.Mutex
	StartTime  time.Time       `json:"start_time"`
	Events     []ResourceEvent `json:"events"`
	imported   int
	authFailed map[string]bool
	scopes     []*scope
	stopped    bool
	requests   map[string]*Request // by key
	emitted    map[string]bool     // short types that any scope returned
	attributes map[string]bool     // whether a filter matched, by key
}

func New() *Report {
	return &Report{
		StartTime:  time.Now(),
		Events:     []ResourceEvent{},
		authFailed: make(map[string]bool),
	}
}

func (r *Report) Add(event ResourceEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Events = append(r.Events, event)
}

// AddImported counts n imported resources without recording an event for each.
// They appear in the summary, but not in the JSON report.
func (r *Report) AddImported(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.imported += n
}

// Grow reserves space for n more events.
func (r *Report) Grow(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Events = slices.Grow(r.Events, n)
}

func (r *Report) IsAuthFailed(sessionKey string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.authFailed[sessionKey]
}

func (r *Report) SetAuthFailed(sessionKey string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.authFailed[sessionKey] = true
}

func (r *Report) HasFailures() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.Events {
		if e.Status == StatusFailed || e.Status == StatusPanic {
			return true
		}
	}
	return false
}

func (r *Report) EventCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.Events)
}

// HasIncompleteSince checks only this import, not earlier scopes in the command.
func (r *Report) HasIncompleteSince(startIdx int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.Events[startIdx:] {
		if e.Status == StatusFailed || e.Status == StatusPanic || (e.Status == StatusSkipped && e.Category == CategoryAuth) {
			return true
		}
	}
	return false
}

func (r *Report) Summary() Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.summaryLocked()
}

func (r *Report) WriteJSON(w io.Writer) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(struct {
		StartTime time.Time       `json:"start_time"`
		Duration  string          `json:"duration"`
		Events    []ResourceEvent `json:"events"`
		Summary   Summary         `json:"summary"`
	}{
		StartTime: r.StartTime,
		Duration:  time.Since(r.StartTime).Round(time.Millisecond).String(),
		Events:    r.Events,
		Summary:   r.summaryLocked(),
	})
}

func (e *ResourceEvent) object() any {
	if e.Object != nil {
		return e.Object
	}
	return e.ResourceID
}

func (r *Report) summaryLocked() Summary {
	s := Summary{
		DurationMs:      time.Since(r.StartTime).Milliseconds(),
		ResourcesImport: r.imported,
	}
	seenFailed := make(map[any]bool)
	seenPanic := make(map[any]bool)
	for _, e := range r.Events {
		switch e.Status {
		case StatusSuccess:
			if e.ResourceID != "" {
				s.ResourcesImport++
			} else {
				s.ServicesSuccess++
			}
		case StatusFailed:
			if e.ResourceID != "" {
				if !seenFailed[e.object()] {
					s.ResourcesFailed++
					seenFailed[e.object()] = true
				}
				s.Failures = append(s.Failures, e)
			} else {
				s.ServicesFailed++
				s.Failures = append(s.Failures, e)
			}
		case StatusPanic:
			if !seenPanic[e.object()] {
				s.ResourcesPanic++
				seenPanic[e.object()] = true
			}
			s.Failures = append(s.Failures, e)
		case StatusSkipped:
			if e.ResourceID != "" {
				s.ResourcesSkipped++
			} else {
				s.ServicesSkipped++
			}
			s.Skipped = append(s.Skipped, e)
		case StatusEmpty:
			s.ServicesSuccess++
		}
	}
	return s
}

func (r *Report) Print() {
	s := r.Summary()
	w := os.Stderr
	duration := time.Duration(s.DurationMs) * time.Millisecond

	fmt.Fprintf(w, "\n")
	fmt.Fprintf(w, "═══════════════════════════════════════════\n")
	fmt.Fprintf(w, " Import Summary\n")
	fmt.Fprintf(w, "═══════════════════════════════════════════\n")
	fmt.Fprintf(w, " Duration:    %s\n", duration.Round(time.Second))
	fmt.Fprintf(w, " Services:    %d success, %d failed, %d skipped\n",
		s.ServicesSuccess, s.ServicesFailed, s.ServicesSkipped)
	fmt.Fprintf(w, " Resources:   %d imported, %d failed, %d panic, %d skipped\n",
		s.ResourcesImport, s.ResourcesFailed, s.ResourcesPanic, s.ResourcesSkipped)
	fmt.Fprintf(w, "═══════════════════════════════════════════\n")

	if len(s.Failures) > 0 {
		fmt.Fprintf(w, " Failures:\n")
		for _, f := range s.Failures {
			label := f.Service
			if f.ResourceType != "" {
				label = f.Service + "/" + f.ResourceType
			}
			errMsg := f.Error
			if len(errMsg) > 300 {
				errMsg = errMsg[:300] + "..."
			}
			fmt.Fprintf(w, "   %s: %s (%s)\n", label, strings.ToUpper(string(f.Category)), errMsg)
		}
	}

	if s.ServicesSkipped > 0 || s.ResourcesSkipped > 0 {
		fmt.Fprintf(w, " Skipped (auth):\n")
		seen := make(map[string]bool)
		names := make([]string, 0)
		for _, sk := range s.Skipped {
			if !seen[sk.Service] {
				seen[sk.Service] = true
				names = append(names, sk.Service)
			}
		}
		fmt.Fprintf(w, "   %s\n", strings.Join(names, ", "))
	}

	if len(s.Failures) > 0 || len(s.Skipped) > 0 {
		fmt.Fprintf(w, "═══════════════════════════════════════════\n")
	}
}

// WriteJSONFile writes the events to a new file. They name resources.
func (r *Report) WriteJSONFile(path string) error {
	return writeFile(path, r.WriteJSON)
}

// WriteFile writes the outcome to a new file.
func (o Outcome) WriteFile(path string) error {
	return writeFile(path, o.Write)
}

func writeFile(path string, write func(io.Writer) error) error {
	// Never truncate a state file or follow a symlink supplied as --report.
	f, err := os.CreateTemp(filepath.Dir(path), ".terraformer-report-*")
	if err != nil {
		return fmt.Errorf("creating report file: %w", err)
	}
	defer os.Remove(f.Name())
	if err := errors.Join(write(f), f.Sync(), f.Close()); err != nil {
		return fmt.Errorf("writing report file: %w", err)
	}
	return os.Link(f.Name(), path)
}
