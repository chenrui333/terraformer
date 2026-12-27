// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"github.com/hashicorp/hcl/v2"
)

// A repeated scalar inventory can vary in quoted labels, plain string
// contents and simple traversals. Never substitute arbitrary expressions,
// escapes, template directives or even whitespace in the parsed shape.
func plainLabel[T string | []byte](b T) bool {
	return len(b) != 0 && nameLength(b) == len(b)
}

// nameLength returns the length of the plain ASCII identifier at the start.
func nameLength[T string | []byte](b T) int {
	for i := range len(b) {
		c := b[i]
		if c == '_' || c|0x20 >= 'a' && c|0x20 <= 'z' || i != 0 && (c == '-' || c >= '0' && c <= '9') {
			continue
		}
		return i
	}
	return len(b)
}

// plainTraversal accepts names with a dot between them, at least two.
func plainTraversal(b []byte) bool {
	for names := 1; ; names++ {
		n := nameLength(b)
		if n == 0 || n == len(b) {
			return n != 0 && names > 1
		}
		if b[n] != '.' {
			return false
		}
		b = b[n+1:]
	}
}

func scalarLiteral(value []byte) bool {
	if path, ok := bytes.CutPrefix(value, []byte("${")); ok {
		path, ok = bytes.CutSuffix(path, []byte("}"))
		return ok && plainTraversal(path)
	}
	for _, c := range value {
		if c < ' ' || c > '~' || c == '"' || c == '\\' || c == '$' || c == '%' {
			return false
		}
	}
	return true
}

// A blockShape is the text that every block of a repeated inventory shares.
type blockShape struct {
	block  *hcl.Block
	prefix []byte   // Of the header, up to the last label.
	keys   [][]byte // Of each attribute, up to its value.
}

// shapeOf parses the first block of a file with HCL, including duplicate
// attribute and label checks. It returns nil if the block is not that simple:
// the regular parser must then diagnose the complete file.
func shapeOf(name string, data []byte) *blockShape {
	end := bytes.Index(data, []byte("\n}\n"))
	if end < 0 {
		return nil
	}
	first := data[:end+3]
	header, body, _ := bytes.Cut(first, []byte("\n"))
	if !bytes.HasSuffix(header, []byte(`" {`)) {
		return nil
	}
	s := &blockShape{prefix: []byte(`output "`)}
	if bytes.HasPrefix(header, []byte(`resource "`)) {
		typ, _, ok := bytes.Cut(header[len(`resource "`):], []byte(`" "`))
		if !ok || !plainLabel(typ) {
			return nil
		}
		s.prefix = header[:len(`resource "`)+len(typ)+3]
	} else if !bytes.HasPrefix(header, s.prefix) {
		return nil
	}
	for !bytes.Equal(body, []byte("}\n")) {
		line, rest, ok := bytes.Cut(body, []byte("\n"))
		key, _, found := bytes.Cut(line, []byte(` = "`))
		if !ok || !found || !plainLabel(bytes.Trim(key, " ")) {
			return nil
		}
		s.keys = append(s.keys, line[:len(key)+4])
		body = rest
	}
	part := parsePart(name, configPart{first, 1})
	if len(part.blocks) != 1 {
		return nil
	}
	s.block = part.blocks[0]
	return s
}

var errIrregular = errors.New("not a repeated block")

// scan checks each block of a file and passes on its label, which is valid only
// during the call, and its line.
func (s *blockShape) scan(ctx context.Context, src io.Reader, visit func(label []byte, line int) error) error {
	in := bufio.NewReaderSize(src, 32<<10)
	number := 0
	next := func() ([]byte, error) {
		line, err := in.ReadSlice('\n')
		number++
		if errors.Is(err, bufio.ErrBufferFull) || errors.Is(err, io.EOF) && len(line) != 0 {
			return nil, errIrregular
		}
		return line, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := next()
		if err == nil && number > 1 && len(line) == 1 {
			line, err = next()
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		label, ok := bytes.CutPrefix(line, s.prefix)
		if ok {
			label, ok = bytes.CutSuffix(label, []byte("\" {\n"))
		}
		if !ok || !plainLabel(label) {
			return errIrregular
		}
		if err := visit(label, number); err != nil {
			return err
		}
		for _, key := range s.keys {
			line, err := next()
			if err == nil {
				value, ok := bytes.CutPrefix(line, key)
				if ok {
					value, ok = bytes.CutSuffix(value, []byte("\"\n"))
				}
				if ok && scalarLiteral(value) {
					continue
				}
				err = errIrregular
			}
			return unexpectedEnd(err)
		}
		if line, err := next(); err != nil || !bytes.Equal(line, []byte("}\n")) {
			return unexpectedEnd(cmp.Or(err, errIrregular))
		}
	}
}

func unexpectedEnd(err error) error {
	if errors.Is(err, io.EOF) {
		return errIrregular
	}
	return err
}

// validateRepeated reads the file twice, one line at a time, and returns its
// digest. The first pass checks all blocks against the shape of the first one,
// before the second visits any. So an irregular block can fall back to the
// regular parser without replaying a visitor or losing diagnostics.
func validateRepeated(ctx context.Context, name string, open func() (io.ReadCloser, error), visit func(*hcl.Block) error) (string, bool, error) {
	pass := func(read func(io.Reader) error) (string, error) {
		f, err := open()
		if err != nil {
			return "", err
		}
		h := sha256.New()
		err = errors.Join(read(io.TeeReader(f, h)), f.Close())
		return fmt.Sprintf("%x", h.Sum(nil)), err
	}
	var shape *blockShape
	_, err := pass(func(src io.Reader) error {
		first := make([]byte, validationChunk)
		n, err := io.ReadFull(src, first)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return err
		}
		shape = shapeOf(name, first[:n])
		return nil
	})
	if err != nil || shape == nil {
		return "", false, err
	}
	sum, err := pass(func(src io.Reader) error {
		return shape.scan(ctx, src, func([]byte, int) error { return nil })
	})
	if errors.Is(err, errIrregular) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	block := shape.block
	again, err := pass(func(src io.Reader) error {
		return shape.scan(ctx, src, func(label []byte, line int) error {
			block.Labels[len(block.Labels)-1] = string(label)
			block.DefRange.Start.Line = line
			return visit(block)
		})
	})
	if err == nil && again != sum {
		err = fmt.Errorf("staged file %s changed during validation", name)
	}
	return sum, true, err
}
