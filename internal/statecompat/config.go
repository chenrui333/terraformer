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

// decode reads a configuration. References to other resources stay unknown.
func (s *subject) decode(source []byte) (cty.Value, error) {
	if s.spec == nil {
		s.spec = s.block.DecoderSpec()
	}
	value, diags := configschema.DecodeResourceAs(source, s.spec, s.kind, resourceName)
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
