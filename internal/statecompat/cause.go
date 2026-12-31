// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/zclconf/go-cty/cty"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The causes why the check does not plan a type or one of its variants. Each one
// needs evidence from the check. Everything else is unknown.
// tests/providers/matrix.py explains them, and docs/provider-architecture.md.
const (
	causeAPI        = "api"        // the provider names a missing connection
	causeCrash      = "crash"      // the plugin stops
	causeDiscovery  = "discovery"  // only discovery knows a part of the output
	causeDropped    = "dropped"    // the provider plans a state without the block
	causeDynamic    = "dynamic"    // the provider refuses an argument without a fixed type
	causeExcluded   = "excluded"   // the service reports that it leaves the object out
	causeFinding    = "finding"    // the provider refuses or changes the files of Terraformer
	causeHook       = "hook"       // a hook of Terraformer crashes
	causeLimit      = "limit"      // the check stops after a fixed number of calls
	causeOldSDK     = "old-sdk"    // the old plugin SDK changes its own plan
	causeRefusal    = "refusal"    // a hook reports an error, so an import fails for this object
	causeReference  = "reference"  // the configuration refers to another object
	causeTimeout    = "timeout"    // the plugin or a hook does not answer
	causeUnknown    = "unknown"    // the check only has the message
	causeUnstable   = "unstable"   // another provider changes its own plan
	causeValidation = "validation" // the provider names arguments that do not go together
	causeValue      = "value"      // the provider refuses the value of one argument
	causeWriteOnly  = "write-only" // the provider refuses a write-only argument
)

// blockers has each cause that keeps a type from being planned. The first one
// belongs to the recorded reason.
type blockers struct {
	first string
	all   map[string]bool
}

func (b *blockers) note(cause string) {
	if b.all == nil {
		b.all = make(map[string]bool)
	}
	b.all[cause] = true
}

// stop records the reason for a stage. A worse reason can hide it, but not its cause.
func (b *blockers) stop(stages Stages, stage, reason, cause string) {
	before := stages[stagePlan]
	stages.stop(stage, reason)
	if stage == stageStable {
		return // The type is planned.
	}
	b.note(cause)
	if stages[stagePlan] != before {
		b.first = cause
	}
}

func (b *blockers) merge(other blockers, replaces bool) {
	for cause := range other.all {
		b.note(cause)
	}
	if replaces {
		b.first = other.first
	}
}

func (b *blockers) list() []string {
	if b.first == "" {
		return nil
	}
	others := slices.DeleteFunc(slices.Sorted(maps.Keys(b.all)), func(cause string) bool { return cause == b.first })
	return append([]string{b.first}, others...)
}

// failureOf names what kept the plugin from an answer about the configuration. It
// is empty if the provider refuses the configuration. The error of a stopped plugin
// can name its socket, so the text counts only for a plugin that answers.
func failureOf(err error) string {
	switch text := err.Error(); {
	case timedOut(err):
		return causeTimeout
	case errors.Is(err, errCrashed):
		return causeCrash
	case networkMessage.MatchString(text), unconfigured.MatchString(text):
		return causeAPI
	case errors.Is(err, errTooMany):
		return causeLimit
	}
	return ""
}

// causeOf names the cause behind an error of the plugin for a configuration.
func (s *subject) causeOf(t tree, err error) string {
	if cause := failureOf(err); cause != "" {
		return cause
	}
	var refused refusal
	if errors.As(err, &refused) {
		return s.causeOfProblem(t, refused[0])
	}
	return causeUnknown
}

// timedOut tells a plugin that does not answer from one that reports its API.
func timedOut(err error) bool {
	return errors.Is(err, errCrashed) && status.Code(err) == codes.DeadlineExceeded
}

func (c change) cause() string {
	if c.legacy {
		return causeOldSDK
	}
	return causeUnstable
}

var (
	combination = regexp.MustCompile(`(?i)one of|at least one|(?:conflict|mutually|together|combination)|required (?:when|if|for|with)|must (?:also )?be (?:set|specified|configured|provided|present)|only (?:be )?(?:valid|supported|allowed|applicable)`)
	argument    = regexp.MustCompile("[\"'`]([a-z][a-z0-9_.]*)[\"'`]|\\b([a-z][a-z0-9]*_[a-z0-9_]+)\\b")
)

// causeOfProblem names the cause if the check cannot resolve a problem. It needs
// the exact argument from the provider, or the other arguments in its message.
func (s *subject) causeOfProblem(t tree, problem Problem) string {
	path := strings.Join(problem.Path, ".")
	names := make(map[string]bool)
	all := s.shape.locations(t, nil)
	for _, l := range all {
		names[l.name] = true
	}
	namesAnother := func(own string) bool {
		others := argumentsIn(problem.Message, names)
		delete(others, own)
		return len(others) != 0
	}
	for _, l := range all {
		if path == "" || l.path() != path {
			continue
		}
		if child, ok := l.shape.kids[l.name]; ok && child.needsWriteOnly() {
			return causeWriteOnly
		}
		if attr := l.shape.attributes[l.name]; attr != nil {
			switch {
			case attr.WriteOnly:
				return causeWriteOnly
			case attr.NestedType == nil && (attr.Type == cty.NilType || attr.Type.HasDynamicTypes()):
				return causeDynamic
			case l.set && !namesAnother(l.name) && !combination.MatchString(strings.ReplaceAll(problem.Message, "one of", "")):
				return causeValue
			}
		}
	}
	together := argumentsIn(problem.Message, names)
	if len(problem.Path) != 0 {
		together[problem.Path[len(problem.Path)-1]] = true
	}
	if len(together) > 1 && combination.MatchString(problem.Message) {
		return causeValidation
	}
	return causeUnknown
}

// argumentsIn finds the known arguments that a message names.
func argumentsIn(message string, known map[string]bool) map[string]bool {
	found := make(map[string]bool)
	for _, match := range argument.FindAllStringSubmatch(message, -1) {
		name := match[1] + match[2]
		if name = name[strings.LastIndexByte(name, '.')+1:]; known[name] {
			found[name] = true
		}
	}
	return found
}

// causeOfConfig names the cause if a configuration cannot be decoded.
func causeOfConfig(err error) string {
	if strings.Contains(err.Error(), "Self-referential block") {
		return causeReference // Every generated name is the same.
	}
	return causeFinding
}

// A skipped error tells why a service does not import an object.
type skipped struct{ message, cause string }

func (s skipped) Error() string { return errSkipped.Error() + s.message }

func (skipped) Unwrap() error { return errSkipped }

// causeOfSkip reads the reason that a service counted.
func causeOfSkip(skips []importreport.Skip) string {
	for _, skip := range skips {
		switch skip.Reason {
		case importreport.ReasonCredential, importreport.ReasonUnsupported, importreport.ReasonProviderManaged:
			return causeExcluded
		case importreport.ReasonIncompleteDiscovery:
			return causeDiscovery
		}
	}
	return causeUnknown
}
