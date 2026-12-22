// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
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
	addresses := make(map[tfcompat.ResourceAddress]bool, count)
	for _, r := range snapshot.Resources {
		address := tfcompat.ResourceAddress{Type: r.Type, Name: r.Name}
		if addresses[address] {
			return fmt.Errorf("duplicate state address %s", &address)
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
				address := tfcompat.ResourceAddress{Type: block.Labels[0], Name: block.Labels[1]}
				if !addresses[address] {
					return fmt.Errorf("duplicate or missing state for resource %s", &address)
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

// Small groups keep the lexer's repeated token slice growth cheap.
const validationChunk = 4 << 10

type configPart struct {
	data []byte
	line int
}

// Resource and output inventories are independent top-level blocks. Parse
// complete groups so we don't retain a whole inventory's tokens and AST.
// Never split JSON, heredocs or multiline comments on a brace in their data.
func splitConfig(name string, data []byte) []configPart {
	line := hcl.InitialPos.Line
	if strings.HasSuffix(name, ".tf.json") || len(data) <= validationChunk ||
		(!bytes.HasPrefix(data, []byte("resource \"")) && !bytes.HasPrefix(data, []byte("output \""))) ||
		bytes.Contains(data, []byte("<<")) || bytes.Contains(data, []byte("/*")) {
		return []configPart{{data, line}}
	}
	parts := make([]configPart, 0, len(data)/validationChunk+1)
	for len(data) > validationChunk {
		i := bytes.Index(data[validationChunk:], []byte("\n}\n"))
		if i < 0 {
			break
		}
		part := data[:validationChunk+i+3]
		parts = append(parts, configPart{part, line})
		line += bytes.Count(part, []byte{'\n'})
		data = data[len(part):]
	}
	return append(parts, configPart{data, line})
}

type parsedPart struct {
	file   *hcl.File
	blocks hcl.Blocks
	err    error
}

func parsePart(name string, part configPart) parsedPart {
	var file *hcl.File
	var diags hcl.Diagnostics
	if strings.HasSuffix(name, ".tf.json") {
		file, diags = hclparse.NewParser().ParseJSON(part.data, name)
	} else {
		pos := hcl.InitialPos
		pos.Line = part.line
		file, diags = hclsyntax.ParseConfig(part.data, name, pos)
	}
	if diags.HasErrors() {
		return parsedPart{err: fmt.Errorf("invalid generated configuration %s: %s", name, diags.Error())}
	}
	content, _, diags := file.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{
		{Type: "resource", LabelNames: []string{"type", "name"}},
		{Type: "output", LabelNames: []string{"name"}},
	}})
	if diags.HasErrors() {
		return parsedPart{file: file, err: fmt.Errorf("invalid generated blocks in %s: %s", name, diags.Error())}
	}
	return parsedPart{file: file, blocks: content.Blocks}
}

// Parts parse concurrently in bounded batches, but are checked and visited in
// file order so the first reported problem does not depend on scheduling.
func validateBlocks(name string, data []byte, visit func(*hcl.Block) error) error {
	parts := splitConfig(name, data)
	attributes := map[string]bool{}
	parsed := make([]parsedPart, min(len(parts), 8*runtime.GOMAXPROCS(0)))
	for batch := range slices.Chunk(parts, len(parsed)) {
		var wg sync.WaitGroup
		for i, part := range batch {
			wg.Go(func() { parsed[i] = parsePart(name, part) })
		}
		wg.Wait()
		for i := range batch {
			part := parsed[i]
			if len(parts) > 1 && part.file != nil {
				// ParseConfig checks duplicates within each part. Match that check
				// across boundaries without rejecting other top-level block kinds.
				for key := range part.file.Body.(*hclsyntax.Body).Attributes {
					if attributes[key] {
						return fmt.Errorf("duplicate top-level attribute %q in %s", key, name)
					}
					attributes[key] = true
				}
			}
			if part.err != nil {
				return part.err
			}
			for _, block := range part.blocks {
				if err := visit(block); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
