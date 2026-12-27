// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"context"
	"regexp"

	"github.com/hashicorp/hcl/v2"
)

// A repeated scalar inventory can vary in quoted labels, plain string
// contents and simple traversals. Never substitute arbitrary expressions,
// escapes, template directives or even whitespace in the parsed shape.
var (
	plainLabel     = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9-]*$`)
	plainTraversal = regexp.MustCompile(`^\$\{[a-zA-Z_][a-zA-Z_0-9-]*(\.[a-zA-Z_][a-zA-Z_0-9-]*)+\}$`)
)

func scalarLiteral(value []byte) bool {
	if bytes.HasPrefix(value, []byte("${")) {
		return plainTraversal.Match(value)
	}
	for _, c := range value {
		if c < ' ' || c > '~' || c == '"' || c == '\\' || c == '$' || c == '%' {
			return false
		}
	}
	return true
}

// Parse one complete block with HCL, including duplicate attribute and label
// checks. Check the entire file against that exact shape before visiting any
// labels, so an irregular block can fall back to the normal parser without
// replaying a visitor or losing diagnostics. No shape survives this file.
func validateRepeated(ctx context.Context, name string, data []byte, visit func(*hcl.Block) error) (bool, error) {
	end := bytes.Index(data, []byte("\n}\n"))
	if end < 0 || end > validationChunk {
		return false, nil
	}
	first := data[:end+3]
	header, body, _ := bytes.Cut(first, []byte("\n"))
	if !bytes.HasSuffix(header, []byte(`" {`)) {
		return false, nil
	}
	prefix := []byte(`output "`)
	if bytes.HasPrefix(header, []byte(`resource "`)) {
		typ, _, ok := bytes.Cut(header[len(`resource "`):], []byte(`" "`))
		if !ok || !plainLabel.Match(typ) {
			return false, nil
		}
		prefix = header[:len(`resource "`)+len(typ)+3]
	} else if !bytes.HasPrefix(header, prefix) {
		return false, nil
	}
	var keys [][]byte
	for !bytes.Equal(body, []byte("}\n")) {
		line, rest, ok := bytes.Cut(body, []byte("\n"))
		key, _, found := bytes.Cut(line, []byte(` = "`))
		if !ok || !found || !plainLabel.Match(bytes.Trim(key, " ")) {
			return false, nil
		}
		keys = append(keys, line[:len(key)+4])
		body = rest
	}
	part := parsePart(name, configPart{first, 1})
	// A failed parse produces no blocks. Let the regular parser diagnose
	// the complete file rather than reporting an error from a tentative split.
	if len(part.blocks) != 1 {
		return false, nil
	}
	block := part.blocks[0]
	type occurrence struct{ offset, line int }
	// Estimate from the first block. Delimiters elsewhere can be heredoc text.
	labels := make([]occurrence, 0, len(data)/len(first)+1)
	line := 1
	file := data
	for len(data) != 0 {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if !bytes.HasPrefix(data, prefix) {
			return false, nil
		}
		label, rest, ok := bytes.Cut(data[len(prefix):], []byte("\" {\n"))
		if !ok || !plainLabel.Match(label) {
			return false, nil
		}
		labels = append(labels, occurrence{len(file) - len(data) + len(prefix), line})
		data = rest
		for _, key := range keys {
			if !bytes.HasPrefix(data, key) {
				return false, nil
			}
			value, rest, ok := bytes.Cut(data[len(key):], []byte("\"\n"))
			if !ok || !scalarLiteral(value) {
				return false, nil
			}
			data = rest
		}
		if !bytes.HasPrefix(data, []byte("}\n")) {
			return false, nil
		}
		data = data[2:]
		line += len(keys) + 2
		if len(data) != 0 && data[0] == '\n' {
			data = data[1:]
			line++
		}
	}
	for _, label := range labels {
		if err := ctx.Err(); err != nil {
			return true, err
		}
		name, _, _ := bytes.Cut(file[label.offset:], []byte(`"`))
		block.Labels[len(block.Labels)-1] = string(name)
		block.DefRange.Start.Line = label.line
		if err := visit(block); err != nil {
			return true, err
		}
	}
	return true, nil
}
