// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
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
		return validateBlocks(name, data, func(block *hcl.Block) error {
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
			return nil
		})
	})
	if err != nil {
		return err
	}
	if len(addresses) != 0 || len(snapshot.Outputs) != 0 {
		return fmt.Errorf("configuration missing %d state resources and %d outputs", len(addresses), len(snapshot.Outputs))
	}
	return nil
}

const validationChunk = 128 << 10

// Resource and output inventories are independent top-level blocks. Parse
// complete groups so we don't retain a whole inventory's tokens and AST.
// Never split JSON, heredocs or multiline comments on a brace in their data.
func validateBlocks(name string, data []byte, visit func(*hcl.Block) error) error {
	schema := &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
		{Type: "resource", LabelNames: []string{"type", "name"}},
		{Type: "output", LabelNames: []string{"name"}},
	}}
	isJSON := strings.HasSuffix(name, ".tf.json")
	chunked := !isJSON && len(data) > validationChunk &&
		(bytes.HasPrefix(data, []byte("resource \"")) || bytes.HasPrefix(data, []byte("output \""))) &&
		!bytes.Contains(data, []byte("<<")) && !bytes.Contains(data, []byte("/*"))
	pos := hcl.InitialPos
	attributes := map[string]bool{}
	for {
		part := data
		if chunked && len(data) > validationChunk {
			if i := bytes.Index(data[validationChunk:], []byte("\n}\n")); i >= 0 {
				part = data[:validationChunk+i+3]
			}
		}
		var file *hcl.File
		var diags hcl.Diagnostics
		if isJSON {
			file, diags = hclparse.NewParser().ParseJSON(part, name)
		} else {
			file, diags = hclsyntax.ParseConfig(part, name, pos)
		}
		if diags.HasErrors() {
			return fmt.Errorf("invalid generated configuration %s: %s", name, diags.Error())
		}
		if chunked {
			// ParseConfig checks duplicates within each part. Match that check
			// across boundaries without rejecting other top-level block kinds.
			for key := range file.Body.(*hclsyntax.Body).Attributes {
				if attributes[key] {
					return fmt.Errorf("duplicate top-level attribute %q in %s", key, name)
				}
				attributes[key] = true
			}
		}
		content, _, diags := file.Body.PartialContent(schema)
		if diags.HasErrors() {
			return fmt.Errorf("invalid generated blocks in %s: %s", name, diags.Error())
		}
		for _, block := range content.Blocks {
			if err := visit(block); err != nil {
				return err
			}
		}
		if len(part) == len(data) {
			return nil
		}
		pos.Line += bytes.Count(part, []byte{'\n'})
		data = data[len(part):]
	}
}
