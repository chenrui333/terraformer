// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/zclconf/go-cty/cty"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestCausesOfProblems(t *testing.T) {
	secret := configschema.Block{Attributes: map[string]*configschema.Attribute{"token": {Type: cty.String, Required: true, WriteOnly: true}}}
	s := &subject{shape: shapeOf(&configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"name": {Type: cty.String, Required: true}, "value": {Type: cty.DynamicPseudoType, Optional: true},
			"password": {Type: cty.String, Optional: true, WriteOnly: true},
		},
		BlockTypes: map[string]*configschema.NestedBlock{"login": {Nesting: configschema.NestingList, Block: secret}},
	})}
	for _, tc := range []struct {
		path          []string
		message, want string
	}{
		{[]string{"name"}, "name is not a valid color", causeValue},
		{nil, "something is wrong", causeUnknown},
		{nil, `"name" must be set`, causeUnknown},
		{[]string{"name"}, `"name" must be set`, causeUnknown},
		{[]string{"name"}, `conflicts with "password"`, causeValidation},
		{nil, `one of "name" or "password" must be set`, causeValidation},
		{nil, `one of "red" or "blue" must be set`, causeUnknown},
		{[]string{"name"}, `must be one of "red" or "blue"`, causeValue},
		{[]string{"other"}, "not valid", causeUnknown},
		{[]string{"value"}, "expected a number", causeDynamic},
		{[]string{"password"}, "needs a version", causeWriteOnly},
		{[]string{"login"}, "not valid", causeWriteOnly},
	} {
		if got := s.causeOfProblem(tree{"name": cty.StringVal("a")}, Problem{Path: tc.path, Message: tc.message}); got != tc.want {
			t.Errorf("%v %q: got %s, want %s", tc.path, tc.message, got, tc.want)
		}
	}
}

// A worse reason hides the others, but not their causes.
func TestAllCausesOfAType(t *testing.T) {
	first, second := Result{Stages: make(Stages)}, Result{Stages: make(Stages)}
	first.blockers.stop(first.Stages, stagePlan, untested+"a", causeLimit)
	first.blockers.stop(first.Stages, stageValid, "refused", causeFinding)
	first.blockers.stop(first.Stages, stageBuilt, "also refused", causeHook)
	first.blockers.stop(first.Stages, stageStable, "replace name", causeUnknown)
	second.blockers.stop(second.Stages, stagePlan, untested+"a", causeCrash) // The same text from another service.
	first.merge(second)
	if got, want := first.blockers.list(), []string{causeFinding, causeCrash, causeHook, causeLimit}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	second.merge(first)
	if got := second.blockers.list(); got[0] != causeFinding || len(got) != 4 {
		t.Errorf("got %q", got)
	}
}

func TestCauseOfErrors(t *testing.T) {
	s := &subject{shape: shapeOf(&configschema.Block{})}
	call := func(code codes.Code, text string) error {
		return fmt.Errorf("%w: plan: %w", errCrashed, status.Error(code, text))
	}
	for want, err := range map[string]error{
		causeTimeout: call(codes.DeadlineExceeded, "context deadline exceeded"),
		causeCrash:   call(codes.Unavailable, `connection error: desc = "transport: error while dialing: dial unix /tmp/plugin1: connect: connection refused"`),
		causeAPI:     refusal{{Message: "Get \"https://example.com\": dial tcp: lookup example.com: no such host"}},
		causeLimit:   errTooMany,
		causeUnknown: refusal{{Message: "no"}},
	} {
		if got := s.causeOf(nil, err); got != want {
			t.Errorf("%v: got %s, want %s", err, got, want)
		}
		words := map[string]string{causeTimeout: "does not answer", causeCrash: "crashes", causeAPI: "asks its API", causeLimit: "too many", causeUnknown: "refuses a value"}
		if got := reasonFor(err, "plans"); !strings.Contains(got, words[want]) {
			t.Errorf("%v: the reason for %s is %q", err, want, got)
		}
	}
	for reason, want := range map[importreport.Reason]string{
		importreport.ReasonCredential: causeExcluded, importreport.ReasonIncompleteDiscovery: causeDiscovery, importreport.ReasonUnavailable: causeUnknown,
	} {
		if got := causeOfSkip([]importreport.Skip{{Reason: reason}}); got != want {
			t.Errorf("%s: got %s, want %s", reason, got, want)
		}
	}
}
