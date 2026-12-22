// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/typedjson"
)

// restoreAWSBlocks rebuilds nested blocks from the typed provider state.
// Flatmap conversion drops blocks without attributes, such as allow {} or
// uri_path {}, although their presence is the configuration.
func restoreAWSBlocks(r *terraformutils.Resource) error {
	if r.Item == nil || r.InstanceState == nil || len(r.InstanceState.TypedAttributes) == 0 {
		return nil
	}
	attributes, err := typedjson.UnmarshalObject(r.InstanceState.TypedAttributes)
	if err != nil {
		return fmt.Errorf("decode %s blocks: %w", r.InstanceInfo.Type, err)
	}
	for name, value := range attributes {
		if blocks := awsConfiguredBlocks(value); blocks != nil {
			r.Item[name] = blocks
		}
	}
	return nil
}

func awsConfiguredBlocks(value any) []any {
	values, _ := value.([]any)
	var blocks []any
	for _, value := range values {
		fields, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		block := make(map[string]any, len(fields))
		for name, field := range fields {
			switch v := field.(type) {
			case nil:
				continue
			case string:
				if v == "" {
					continue
				}
			case []any:
				if len(v) == 0 {
					continue
				}
				if nested := awsConfiguredBlocks(v); nested != nil {
					field = nested
				}
			}
			block[name] = field
		}
		blocks = append(blocks, block)
	}
	return blocks
}
