// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
)

// Decode only the identity fields. Provider state values can be very large
// and must never be included in validation diagnostics.
func (m *manifest) validate(files fs.FS, state []byte) error {
	var snapshot struct {
		Version   int
		Resources []struct{ Type, Name string }
		Outputs   map[string]struct{}
	}
	if err := json.Unmarshal(state, &snapshot); err != nil || snapshot.Version != 4 {
		return errors.New("invalid generated Terraform state")
	}
	count := 0
	for _, n := range m.Counts {
		if n < 0 || n > len(snapshot.Resources)-count {
			return errors.New("invalid generated resource counts")
		}
		count += n
	}
	if len(snapshot.Resources) != count {
		return fmt.Errorf("expected %d resources, got %d in state", count, len(snapshot.Resources))
	}
	addresses := make(map[string]bool, count)
	for _, r := range snapshot.Resources {
		address := r.Type + "." + r.Name
		if addresses[address] {
			return fmt.Errorf("duplicate state address %s", address)
		}
		addresses[address] = true
	}
	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." || (entry.IsDir() && name == "data") || name == stateName {
			return nil
		}
		if !entry.Type().IsRegular() || !generatedName(name) {
			return fmt.Errorf("invalid staged file %q", name)
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		m.Files[name] = digest(data)
		if strings.HasPrefix(name, "data/") {
			return nil
		}
		parser := hclparse.NewParser()
		parse := parser.ParseHCL
		if strings.HasSuffix(name, ".tf.json") {
			parse = parser.ParseJSON
		}
		file, diags := parse(data, name)
		if diags.HasErrors() {
			return fmt.Errorf("invalid generated configuration %s: %s", name, diags.Error())
		}
		content, _, diags := file.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
			{Type: "resource", LabelNames: []string{"type", "name"}},
			{Type: "output", LabelNames: []string{"name"}},
		}})
		if diags.HasErrors() {
			return fmt.Errorf("invalid generated blocks in %s: %s", name, diags.Error())
		}
		for _, block := range content.Blocks {
			switch block.Type {
			case "resource":
				address := block.Labels[0] + "." + block.Labels[1]
				if !addresses[address] {
					return fmt.Errorf("duplicate or missing state for resource %s", address)
				}
				delete(addresses, address)
			case "output":
				key := block.Labels[0]
				if _, ok := snapshot.Outputs[key]; !ok {
					return fmt.Errorf("duplicate or missing state for output %s", key)
				}
				delete(snapshot.Outputs, key)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(addresses) != 0 || len(snapshot.Outputs) != 0 {
		return fmt.Errorf("configuration missing %d state resources and %d outputs", len(addresses), len(snapshot.Outputs))
	}
	return nil
}
