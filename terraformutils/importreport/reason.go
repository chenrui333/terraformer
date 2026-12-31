// SPDX-License-Identifier: Apache-2.0

package importreport

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/internal/sorting"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Reason is a stable code that says why an import lacks something.
// docs/import-outcome.md describes each code for users.
type Reason string

const (
	// Objects that an import leaves out by design. They do not make it
	// incomplete. Use these codes only for what the service says about the
	// object. A name or a default flag that a user could also have chosen is
	// a guess, and needs a code from the second group.
	ReasonDeleted         Reason = "deleted"          // it is deleted, being deleted or retired
	ReasonDuplicate       Reason = "duplicate"        // another resource in the output contains it
	ReasonOwnership       Reason = "ownership"        // another account, project or tool owns it
	ReasonProviderManaged Reason = "provider-managed" // the platform creates and manages it
	ReasonUnavailable     Reason = "unavailable"      // the account, region or plan does not offer it

	// Objects that the user may expect in the output. They make an import
	// incomplete.
	ReasonAuthentication      Reason = "authentication"       // the session is missing, invalid or expired
	ReasonCancelled           Reason = "cancelled"            // the user interrupted the command
	ReasonConversion          Reason = "conversion"           // state could not become configuration
	ReasonCredential          Reason = "credential"           // the output would hold or lose a secret
	ReasonIncompleteDiscovery Reason = "incomplete-discovery" // a list failed or did not return everything
	ReasonInternal            Reason = "internal"             // Terraformer or a provider plugin crashed
	ReasonNotFound            Reason = "not-found"            // an ID filter matched nothing
	ReasonNotReady            Reason = "not-ready"            // the object is changing or failed
	ReasonOperatorInput       Reason = "operator-input"       // only the user can supply or decide something
	ReasonPermission          Reason = "permission"           // access was denied, or cannot be told from a denial
	ReasonProviderError       Reason = "provider-error"       // the provider plugin could not read the object
	ReasonPublication         Reason = "publication"          // the output could not be checked or written
	ReasonRateLimit           Reason = "rate-limit"           // the service throttled the requests
	ReasonUnexplained         Reason = "unexplained"          // a hook dropped the object and gave no reason
	ReasonUnsupported         Reason = "unsupported"          // Terraformer cannot represent the object
)

// The action must not name an object: it is printed in public reports.
var reasonActions = map[Reason]string{
	ReasonAuthentication:      "Sign in again or fix the credentials, then rerun the import.",
	ReasonCancelled:           "Rerun the import and let it finish.",
	ReasonConversion:          "Read the error on stderr. Exclude the service, or report a bug.",
	ReasonCredential:          "Write this configuration by hand and take the secret from a secret store.",
	ReasonDeleted:             "None.",
	ReasonDuplicate:           "None.",
	ReasonIncompleteDiscovery: "Rerun the import. If it fails again, read stderr, or exclude the service.",
	ReasonInternal:            "Report a bug with the redacted log.",
	ReasonNotFound:            "Check the ID, its type, your other filters, and the selected services, regions and account. Use the Terraform import ID.",
	ReasonNotReady:            "Wait until the object is stable, then rerun the import.",
	ReasonOperatorInput:       "Read stderr, then correct the filter or option, check the setting, select the object by ID, or exclude the service.",
	ReasonOwnership:           "None. Import the object from the account or tool that owns it.",
	ReasonPermission:          "Grant read access, or exclude the service if you do not use it.",
	ReasonProviderError:       "Read the error on stderr, then rerun the import or exclude the service.",
	ReasonProviderManaged:     "None. Select the object by ID if you want to manage it.",
	ReasonPublication:         "Read the error on stderr and fix the output location.",
	ReasonRateLimit:           "Rerun later, or import fewer services at a time.",
	ReasonUnavailable:         "None.",
	ReasonUnexplained:         "Report a bug with the resource type. Until it is fixed, write this configuration by hand.",
	ReasonUnsupported:         "Write this configuration by hand, or exclude the service.",
}

// Reasons returns every code in alphabetical order.
func Reasons() []Reason { return slices.Sorted(maps.Keys(reasonActions)) }

// Expected reports that leaving something out for this reason is by design.
func (r Reason) Expected() bool {
	switch r {
	case ReasonDeleted, ReasonDuplicate, ReasonOwnership, ReasonProviderManaged, ReasonUnavailable:
		return true
	}
	return false
}

// Acceptable reports that a user can accept skipped objects for this reason.
// The other reasons say that Terraformer does not know what it left out. No
// reason makes a failure, an unread list or a requested object acceptable.
func (r Reason) Acceptable() bool {
	switch r {
	case ReasonCredential, ReasonNotReady, ReasonOperatorInput, ReasonUnsupported:
		return true
	}
	return false
}

// Action says what the user has to do.
func (r Reason) Action() string { return reasonActions[r] }

// A StopError ends discovery for the whole command, because every further
// request would fail too, or make things worse. Its text is a Guidance.
type StopError struct {
	Reason Reason
	Text   Guidance
}

func (e *StopError) Error() string { return string(e.Text) }

func (e *StopError) Unwrap() error { return WithReason(e.Reason, e.Text) }

// WithReason adds a code to an error without changing its text.
func WithReason(reason Reason, err error) error {
	if err == nil {
		return nil
	}
	return &reasonError{reason, err}
}

type reasonError struct {
	reason Reason
	error
}

func (e *reasonError) Unwrap() error { return e.error }

// ReasonFor returns the code of an error. The fallback applies if neither the
// error nor its category has one.
func ReasonFor(err error, fallback Reason) Reason {
	if e, ok := errors.AsType[*reasonError](err); ok {
		return e.reason
	}
	if errors.Is(err, context.Canceled) {
		return ReasonCancelled
	}
	switch ClassifyError(err) {
	case CategoryAuth:
		return ReasonAuthentication
	case CategoryRateLimit:
		return ReasonRateLimit
	}
	if status.Code(err) == codes.PermissionDenied {
		return ReasonPermission
	}
	return fallback
}

// A Skip counts what one service left out for one reason. It has no names or
// IDs, so that reports can print it.
type Skip struct {
	Reason Reason
	Type   string // Terraform resource type, or empty for the whole service
	// Objects that discovery saw and left out.
	Objects int
	// Lists that discovery could not read. Nothing is known about their content.
	Lists int
	// Lists that discovery did not ask for, because the user must first select
	// something. The user knows that, so a skip can be accepted.
	Unselected int
	// Requested says that an ID filter names the objects. Leaving them out is
	// never expected then.
	Requested bool
}

// Skips collects the skips of one service. A nil collector ignores them.
type Skips struct {
	mu       sync.Mutex
	rows     []Skip
	filtered map[string]int
	omitted  map[string]int
	// IDs that filters name. They never leave the process.
	named map[string]bool
	lost  map[string]bool // see Lost
}

// Lost records that an object of this type, which an ID filter names, was
// dropped after discovery had found it. The skip that explains the drop does
// not say which object it means, so all skips of the type, and those without a
// type, count as requested.
func (s *Skips) Lost(resourceType string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lost == nil {
		s.lost = make(map[string]bool)
	}
	s.lost[resourceType] = true
}

// Name records that discovery saw an object that an ID filter names.
func (s *Skips) Name(id string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.named == nil {
		s.named = make(map[string]bool)
	}
	s.named[id] = true
}

// Named reports whether Name recorded the ID.
func (s *Skips) Named(id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.named[id]
}

var resourceType = lazyregexp.New(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// Add merges a skip with earlier ones of the same kind.
func (s *Skips) Add(skip Skip) {
	if s == nil || skip.Objects <= 0 && skip.Lists <= 0 && skip.Unselected <= 0 {
		return
	}
	// Reports are public. Never let a caller's mistake print a name.
	if !resourceType.MatchString(skip.Type) {
		skip.Type = ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.rows {
		if row := &s.rows[i]; row.Reason == skip.Reason && row.Type == skip.Type && row.Requested == skip.Requested {
			row.Objects += skip.Objects
			row.Lists += skip.Lists
			row.Unselected += skip.Unselected
			return
		}
	}
	s.rows = append(s.rows, skip)
}

// Filtered records objects that filters exclude. It explains why a hook drops
// them, but reports do not show it.
func (s *Skips) Filtered(resourceType string, objects int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.filtered == nil {
		s.filtered = make(map[string]int)
	}
	s.filtered[resourceType] += objects
}

// Omitted records arguments that are missing in the configuration of imported
// objects of a type, because the provider rejects their values.
func (s *Skips) Omitted(resourceType string, arguments int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.omitted == nil {
		s.omitted = make(map[string]int)
	}
	s.omitted[resourceType] += arguments
}

func (s *Skips) notes() []Note {
	s.mu.Lock()
	defer s.mu.Unlock()
	var notes []Note
	for _, typ := range slices.Sorted(maps.Keys(s.omitted)) {
		if resourceType.MatchString(typ) {
			notes = append(notes, Note{Code: noteRejected, Type: typ, Arguments: s.omitted[typ]})
		}
	}
	return notes
}

// Explained counts the objects of each type that have a reason or that filters
// exclude.
func (s *Skips) Explained() map[string]int {
	objects := make(map[string]int)
	if s == nil {
		return objects
	}
	for _, skip := range s.All() {
		objects[skip.Type] += skip.Objects
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for typ, n := range s.filtered {
		objects[typ] += n
	}
	return objects
}

// All returns the skips ordered by reason and type.
func (s *Skips) All() []Skip {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := slices.Clone(s.rows)
	for i := range rows {
		if row := &rows[i]; row.Objects != 0 && (s.lost[row.Type] || row.Type == "" && len(s.lost) != 0) {
			row.Requested = true
		}
	}
	sorting.Func(rows, func(a, b Skip) int {
		if n := strings.Compare(string(a.Reason), string(b.Reason)); n != 0 {
			return n
		}
		if n := strings.Compare(a.Type, b.Type); n != 0 {
			return n
		}
		return compareBool(a.Requested, b.Requested)
	})
	return rows
}
