// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

type stateIndex struct {
	version   int
	outputs   map[string]struct{}
	addresses map[tfcompat.ResourceAddress]bool
}

// Stream the resources array for both staged validation and prior-state
// metadata checks. A Decoder.Decode of the outer object buffers all of it.
func walkState(ctx context.Context, src io.Reader, index *stateIndex, resource func(*json.Decoder) error) error {
	dec := json.NewDecoder(src)
	invalid := errors.New("invalid generated Terraform state")
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return invalid
	}
	seenResources := false
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return invalid
		}
		switch {
		case strings.EqualFold(key, "resources"):
			if seenResources {
				return invalid
			}
			seenResources = true
			if token, err := dec.Token(); err != nil || token != json.Delim('[') {
				return invalid
			}
			for dec.More() {
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := resource(dec); err != nil {
					return err
				}
			}
			if token, err := dec.Token(); err != nil || token != json.Delim(']') {
				return invalid
			}
		case strings.EqualFold(key, "outputs"):
			var dst any = &struct{}{}
			if index != nil {
				dst = &index.outputs
			}
			if dec.Decode(dst) != nil {
				return invalid
			}
		case index != nil && strings.EqualFold(key, "version"):
			if dec.Decode(&index.version) != nil {
				return invalid
			}
		default:
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return invalid
			}
		}
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') {
		return invalid
	}
	if _, err := dec.Token(); err != io.EOF {
		return invalid
	}
	return ctx.Err()
}

// Decode only the identity fields. Provider state values can be very large
// and must never be included in validation diagnostics.
func (index *stateIndex) readBytes(state []byte) error {
	var snapshot struct {
		Version   int
		Resources []tfcompat.ResourceAddress
		Outputs   map[string]struct{}
	}
	if err := json.Unmarshal(state, &snapshot); err != nil {
		return errors.New("invalid generated Terraform state")
	}
	index.version, index.outputs = snapshot.Version, snapshot.Outputs
	index.addresses = make(map[tfcompat.ResourceAddress]bool, len(snapshot.Resources))
	for _, address := range snapshot.Resources {
		if err := index.add(address); err != nil {
			return err
		}
	}
	return nil
}

func (index *stateIndex) add(address tfcompat.ResourceAddress) error {
	if index.addresses[address] {
		return fmt.Errorf("duplicate state address %s", &address)
	}
	index.addresses[address] = true
	return nil
}

func (index *stateIndex) readStream(ctx context.Context, files fs.FS, expected string) error {
	state, err := files.Open(stateName)
	if err != nil {
		return err
	}
	h := sha256.New()
	index.addresses = make(map[tfcompat.ResourceAddress]bool)
	err = walkState(ctx, io.TeeReader(state, h), index, func(dec *json.Decoder) error {
		var address tfcompat.ResourceAddress
		if dec.Decode(&address) != nil {
			return errors.New("invalid generated Terraform state")
		}
		return index.add(address)
	})
	if err := errors.Join(err, state.Close()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != expected {
		return errors.New("invalid generated Terraform state")
	}
	return nil
}

func (m *manifest) validate(ctx context.Context, files fs.FS, index *stateIndex) error {
	if index.version != 4 {
		return errors.New("invalid generated Terraform state")
	}
	count := 0
	for _, n := range m.Counts {
		if n < 0 || n > len(index.addresses)-count {
			return errors.New("invalid generated resource counts")
		}
		count += n
	}
	if len(index.addresses) != count {
		return fmt.Errorf("expected %d resources, got %d in state", count, len(index.addresses))
	}
	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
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
		return validateBlocks(ctx, name, data, func(block *hcl.Block) error {
			switch block.Type {
			case "resource":
				address := tfcompat.ResourceAddress{Type: block.Labels[0], Name: block.Labels[1]}
				if !index.addresses[address] {
					return fmt.Errorf("duplicate or missing state for resource %s", &address)
				}
				delete(index.addresses, address)
			case "output":
				key := block.Labels[0]
				if _, ok := index.outputs[key]; !ok {
					return fmt.Errorf("duplicate or missing state for output %s", key)
				}
				delete(index.outputs, key)
			}
			return nil
		})
	})
	if err != nil {
		return err
	}
	if len(index.addresses) != 0 || len(index.outputs) != 0 {
		return fmt.Errorf("configuration missing %d state resources and %d outputs", len(index.addresses), len(index.outputs))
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
func validateBlocks(ctx context.Context, name string, data []byte, visit func(*hcl.Block) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data) > validationChunk && strings.HasSuffix(name, ".tf") {
		if ok, err := validateRepeated(ctx, name, data, visit); ok || err != nil {
			return err
		}
	}
	parts := splitConfig(name, data)
	attributes := map[string]bool{}
	parsed := make([]parsedPart, min(len(parts), runtime.GOMAXPROCS(0), 16))
	for batch := range slices.Chunk(parts, len(parsed)) {
		if err := ctx.Err(); err != nil {
			return err
		}
		var wg sync.WaitGroup
		for i := 1; i < len(batch); i++ {
			wg.Go(func() { parsed[i] = parsePart(name, batch[i]) })
		}
		parsed[0] = parsePart(name, batch[0])
		wg.Wait()
		for i := range batch {
			part := parsed[i]
			parsed[i] = parsedPart{}
			if err := ctx.Err(); err != nil {
				return err
			}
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
