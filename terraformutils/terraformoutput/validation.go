// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

type stateIndex struct {
	expected  int // A size hint. validate checks the actual counts.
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
	var seenResources, seenOutputs, seenVersion bool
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
			if seenOutputs {
				return invalid
			}
			seenOutputs = true
			if walkOutputs(dec, index) != nil {
				return invalid
			}
		case strings.EqualFold(key, "version"):
			var version int
			if seenVersion || dec.Decode(&version) != nil {
				return invalid
			}
			seenVersion = true
			if index != nil {
				index.version = version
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

// Read outputs one by one too. There is about one for each resource, and the
// decoder would keep a buffer for all of them until the end of the file.
func walkOutputs(dec *json.Decoder, index *stateIndex) error {
	token, err := dec.Token()
	if err != nil || token == nil { // null
		return err
	}
	if token != json.Delim('{') {
		return errors.New("expected an object")
	}
	var value any = new(json.RawMessage) // Not inspected in a prior state.
	if index != nil {
		index.outputs = make(map[string]struct{}, index.expected)
		value = new(struct{})
	}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		if err := dec.Decode(value); err != nil {
			return err
		}
		if index != nil {
			index.outputs[token.(string)] = struct{}{} // Object keys are always strings.
		}
	}
	_, err = dec.Token() // }
	return err
}

// Decode only the identity fields. Provider state values can be very large
// and must never be included in validation diagnostics.
func (index *stateIndex) read(ctx context.Context, src io.Reader) error {
	index.addresses = make(map[tfcompat.ResourceAddress]bool, index.expected)
	return walkState(ctx, src, index, func(dec *json.Decoder) error {
		var address tfcompat.ResourceAddress
		if dec.Decode(&address) != nil {
			return errors.New("invalid generated Terraform state")
		}
		if index.addresses[address] {
			return fmt.Errorf("duplicate state address %s", &address)
		}
		index.addresses[address] = true
		return nil
	})
}

func (index *stateIndex) readStream(ctx context.Context, files fs.FS, expected string) error {
	state, err := files.Open(stateName)
	if err != nil {
		return err
	}
	h := sha256.New()
	err = index.read(ctx, io.TeeReader(state, h))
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
	var buf bytes.Buffer // Holds one file at a time.
	var lines *bufio.Reader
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
		if strings.HasPrefix(name, "data/") {
			m.Files[name], err = hashFile(files, name)
			return err
		}
		visit := func(block *hcl.Block) error {
			switch block.Type {
			case "resource":
				address := tfcompat.ResourceAddress{Type: block.Labels[0], Name: block.Labels[1]}
				if !index.addresses[address] {
					missing := address // Only this copy is allocated.
					return fmt.Errorf("duplicate or missing state for resource %s", &missing)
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
		}
		if info, err := entry.Info(); err == nil && info.Size() > validationChunk && strings.HasSuffix(name, ".tf") {
			if lines == nil {
				lines = bufio.NewReaderSize(nil, 4*validationChunk)
			}
			sum, ok, err := validateRepeated(ctx, name, lines, func() (io.ReadCloser, error) { return files.Open(name) }, visit)
			if ok || err != nil {
				m.Files[name] = sum
				return err
			}
		}
		if err := readFile(&buf, files, name); err != nil {
			return err
		}
		m.Files[name] = digest(buf.Bytes())
		return validateBlocks(ctx, name, buf.Bytes(), visit)
	})
	if err != nil {
		return err
	}
	if len(index.addresses) != 0 || len(index.outputs) != 0 {
		return fmt.Errorf("configuration missing %d state resources and %d outputs", len(index.addresses), len(index.outputs))
	}
	return nil
}

func hashFile(files fs.FS, name string) (string, error) {
	f, err := files.Open(name)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	return fmt.Sprintf("%x", h.Sum(nil)), errors.Join(err, f.Close())
}

func readFile(buf *bytes.Buffer, files fs.FS, name string) error {
	f, err := files.Open(name)
	if err != nil {
		return err
	}
	buf.Reset()
	if info, err := f.Stat(); err == nil {
		buf.Grow(int(info.Size()) + bytes.MinRead)
	}
	_, err = buf.ReadFrom(f)
	return errors.Join(err, f.Close())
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
	if strings.HasSuffix(name, ".tf.json") {
		blocks, err := jsonBlocks(part.data)
		if err != nil {
			err = fmt.Errorf("invalid generated configuration %s: %w", name, err)
		}
		return parsedPart{blocks: blocks, err: err}
	}
	pos := hcl.InitialPos
	pos.Line = part.line
	file, diags := hclsyntax.ParseConfig(part.data, name, pos)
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

// A jsonBody is checked, but not kept.
type jsonBody struct{}

func (*jsonBody) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	if kind := d.PeekKind(); kind != jsontext.KindBeginObject && kind != jsontext.KindBeginArray && kind != jsontext.KindInvalid {
		return errors.New("a block must be an object")
	}
	return d.SkipValue()
}

// jsonBlocks lists the resources and outputs of a file, ordered by name. The
// decoder rejects repeated names at any depth.
func jsonBlocks(data []byte) (hcl.Blocks, error) {
	var file struct {
		Resources map[string]map[string]jsonBody `json:"resource"`
		Outputs   map[string]jsonBody            `json:"output"`
	}
	if err := jsonv2.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	missing := errors.New("missing block label")
	if file.Resources != nil && len(file.Resources) == 0 || file.Outputs != nil && len(file.Outputs) == 0 {
		return nil, missing
	}
	blocks := make(hcl.Blocks, 0, len(file.Outputs))
	for _, typ := range slices.Sorted(maps.Keys(file.Resources)) {
		if len(file.Resources[typ]) == 0 {
			return nil, missing
		}
		for _, name := range slices.Sorted(maps.Keys(file.Resources[typ])) {
			blocks = append(blocks, &hcl.Block{Type: "resource", Labels: []string{typ, name}})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(file.Outputs)) {
		blocks = append(blocks, &hcl.Block{Type: "output", Labels: []string{name}})
	}
	return blocks, nil
}

// Parts parse concurrently in bounded batches, but are checked and visited in
// file order so the first reported problem does not depend on scheduling.
func validateBlocks(ctx context.Context, name string, data []byte, visit func(*hcl.Block) error) error {
	if err := ctx.Err(); err != nil {
		return err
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
				if err := ctx.Err(); err != nil {
					return err
				}
				if err := visit(block); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
