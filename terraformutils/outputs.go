// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

// Outputs lists the outputs that one resource contributes, each with its own
// name. Most resources have a single one, and a map takes 256 bytes for it.
type Outputs []Output

type Output struct {
	Name string
	tfcompat.OutputState
}

// Saved plans keep outputs in an object by name.

func (o Outputs) MarshalJSONTo(enc *jsontext.Encoder) error {
	byName := make(map[string]tfcompat.OutputState, len(o))
	for _, output := range o {
		byName[output.Name] = output.OutputState
	}
	return json.MarshalEncode(enc, byName, json.Deterministic(true))
}

func (o *Outputs) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var byName map[string]tfcompat.OutputState
	if err := json.UnmarshalDecode(dec, &byName); err != nil {
		return err
	}
	*o = nil
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		*o = append(*o, Output{name, byName[name]})
	}
	return nil
}
