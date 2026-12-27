// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"errors"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/hashicorp/hcl/v2"
	"github.com/zclconf/go-cty/cty"
)

func (s *subject) decode(source []byte) (cty.Value, error) {
	if s.spec == nil {
		s.spec = s.block.DecoderSpec()
	}
	value, diags := configschema.DecodeResource(source, s.spec)
	if diags.HasErrors() {
		return cty.NilVal, diagnosticsError(diags)
	}
	return value, nil
}

func diagnosticsError(diags hcl.Diagnostics) error {
	var all []error
	for _, diag := range diags {
		if diag.Severity == hcl.DiagError {
			all = append(all, fmt.Errorf("%s: %s", diag.Summary, diag.Detail))
		}
	}
	return errors.Join(all...)
}
