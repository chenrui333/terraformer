// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"errors"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

func (s *subject) decode(source []byte) (cty.Value, error) { return s.decodeWith(source, cty.NilVal) }

// decodeWith resolves a reference to the only resource of the check from its
// state. A reference to any other resource stays unknown.
func (s *subject) decodeWith(source []byte, state cty.Value) (cty.Value, error) {
	if s.spec == nil {
		s.spec = s.block.DecoderSpec()
	}
	values := make(map[string]cty.Value)
	if state != cty.NilVal {
		values[s.kind] = cty.ObjectVal(map[string]cty.Value{resourceName: state})
	}
	value, diags := configschema.DecodeResourceWith(source, s.spec, values)
	if diags.HasErrors() {
		return cty.NilVal, diagnosticsError(diags)
	}
	return value, nil
}

func diagnosticsError(diags hcl.Diagnostics) error {
	var all []string
	for _, diag := range diags {
		if diag.Severity == hcl.DiagError {
			all = append(all, diag.Summary+": "+diag.Detail)
		}
	}
	slices.Sort(all) // The decoder reports arguments in random order.
	return errors.New(strings.Join(all, "\n"))
}
