// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"bytes"
	"encoding/binary"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"hash/maphash"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/hcltoken"
	"github.com/chenrui333/terraformer/internal/sorting"
)

// A value stands for an argument, a block or a part of one. It has hashes and
// no text, so neither a report nor an error can show it.
type value struct {
	name string // of an argument or a block
	sums
	parts *parts // only if the hashes do not say everything
}

// Two values with one exact hash are equal. With one loose hash, they differ
// only in ways that a provider can ignore: the order of a list, a number
// written as text, or spaces in JSON.
type sums struct{ exact, loose uint64 }

type parts struct {
	form  form
	open  bool   // a part is a reference or undecided
	typed bool   // of a reference, see scalar
	text  string // of a reference
	list  []value
}

type form uint8

const (
	undecided form = iota // only Terraform can evaluate it
	reference             // to an attribute of a resource
	sequence              // a list
	blocks                // all blocks with one name
	fields                // an object or one block
)

// certainty says what equal or different hashes of a value prove.
type certainty uint8

const (
	certain   certainty = iota
	textual             // a reference that files do not resolve: only equal texts prove something
	uncertain           // equal texts can have different values, too
)

// The seed differs in each run, so a hash tells nothing afterwards.
var seed = maphash.MakeSeed()

func hashText(text string) uint64 { return maphash.String(seed, text) }

func hashAll(kind byte, numbers ...uint64) uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	_ = h.WriteByte(kind)
	var buffer [8]byte
	for _, n := range numbers {
		binary.LittleEndian.PutUint64(buffer[:], n)
		_, _ = h.Write(buffer[:])
	}
	return h.Sum64()
}

// scalar hashes a text, number or bool. Terraform converts an argument to the
// type in the schema. Inside of an object or a list, the type itself can count.
func scalar(kind byte, text string, typed bool) value {
	hash := hashText(text)
	s := sums{hash, hash}
	if kind == 's' {
		s.loose = hashText(plainText(text))
	}
	if typed {
		s.exact = hashAll(kind, hash)
	}
	return value{sums: s}
}

// plainText leaves out what does not change the meaning of a policy or another
// document.
func plainText(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") {
		if raw := jsontext.Value(text); raw.Canonicalize() == nil {
			return string(raw)
		}
	}
	return text
}

var nothing = value{sums: sums{1, 1}} // null

func (v *value) null() bool { return v.parts == nil && v.sums == nothing.sums }

func unknownValue() value { return value{parts: &parts{form: undecided, open: true}} }

// join makes one value of a list, an object or blocks. It keeps the entries only
// if a comparison needs them later.
func join(kind form, list []value) value {
	p := &parts{form: kind, list: list}
	p.open = slices.ContainsFunc(list, func(v value) bool { return v.parts != nil && v.parts.open })
	v := value{sums: p.sum(func(v *value) sums { return v.sums })}
	if p.open || kind == blocks && len(list) == 1 {
		v.parts = p
	}
	return v
}

func (p *parts) sum(of func(*value) sums) sums {
	s := sums{loose: uint64(len(p.list))}
	for i := range p.list {
		part := of(&p.list[i])
		if p.form == fields {
			name := hashText(p.list[i].name)
			s.exact += hashAll('=', name, part.exact) // in any order
			s.loose += hashAll('=', name, part.loose)
		} else {
			s.exact = hashAll(',', s.exact, part.exact)
			s.loose += hashAll(';', part.loose)
		}
	}
	kind := byte('[')
	if p.form == fields {
		kind = '{'
	}
	return sums{hashAll(kind, s.exact, uint64(len(p.list))), hashAll(kind, s.loose)}
}

// A resolver returns the hash of what a reference refers to.
type resolver func(text string) (hash uint64, ok bool)

// total hashes a value after its references are known.
func (v *value) total(resolve resolver) (sums, certainty) {
	p := v.parts
	if p == nil || !p.open {
		return v.sums, certain
	}
	switch p.form {
	case undecided:
		return sums{}, uncertain
	case reference:
		hash, ok := resolve(p.text)
		if !ok {
			hash = hashAll('$', hashText(p.text))
			return sums{hash, hash}, textual
		}
		s := sums{hash, hash}
		if p.typed {
			s.exact = hashAll('s', hash)
		}
		return s, certain
	}
	worst := certain
	return p.sum(func(v *value) sums {
		s, c := v.total(resolve)
		worst = max(worst, c)
		return s
	}), worst
}

// block returns the arguments of a block that is the only one with its name.
func (v *value) block() ([]value, bool) {
	if v.parts == nil || v.parts.form != blocks || len(v.parts.list) != 1 {
		return nil, false
	}
	if body := v.parts.list[0].parts; body != nil && body.form == fields {
		return body.list, true
	}
	return nil, false
}

func find(list []value, name string) *value {
	if i, ok := slices.BinarySearchFunc(list, name, func(v value, name string) int { return strings.Compare(v.name, name) }); ok {
		return &list[i]
	}
	return nil
}

// A bodyBuilder collects the arguments and blocks of one block.
type bodyBuilder struct {
	list   []value
	bodies map[string][]value
}

func (b *bodyBuilder) argument(name string, v value) {
	if !v.null() { // as if it were not there
		v.name = name
		b.list = append(b.list, v)
	}
}

func (b *bodyBuilder) block(name string, body value) {
	if b.bodies == nil {
		b.bodies = make(map[string][]value)
	}
	b.bodies[name] = append(b.bodies[name], body)
}

// entries returns the arguments by name.
func (b *bodyBuilder) entries() []value {
	for name, bodies := range b.bodies {
		if len(bodies) > 1 {
			for i := range bodies {
				if p := bodies[i].parts; p != nil && !p.open {
					bodies[i].parts = nil // nothing compares them one by one
				}
			}
		}
		v := join(blocks, slices.Clip(bodies))
		v.name = name
		b.list = append(b.list, v)
	}
	sorting.StableFunc(b.list, func(a, b value) int { return strings.Compare(a.name, b.name) })
	return slices.Clone(b.list) // Without the room to grow. A large output has millions of values.
}

// contents reads a block up to its closing brace.
func (p *tokens) contents() (value, error) {
	var b bodyBuilder
	err := p.body(func(name string, labels []string, block bool) error {
		switch {
		case block && name == "dynamic" && len(labels) == 1:
			b.argument(labels[0], unknownValue())
			return p.skipBody()
		case block:
			v, err := p.contents()
			b.block(name, v)
			return err
		}
		e, err := p.expression(false)
		if err == nil {
			b.argument(name, build(e.tokens, false, 0))
		}
		return err
	})
	if err != nil {
		return value{}, err
	}
	entries := b.entries()
	v := join(fields, entries)
	if v.parts == nil {
		v.parts = &parts{form: fields, list: entries}
	}
	return v, nil
}

// build hashes an expression. The caller has checked its brackets.
func build(list []hcltoken.Token, typed bool, depth int) value {
	for len(list) != 0 && list[0].Type == hcltoken.TokenNewline {
		list = list[1:]
	}
	for len(list) != 0 && list[len(list)-1].Type == hcltoken.TokenNewline {
		list = list[:len(list)-1]
	}
	if len(list) == 0 || depth > maxDepth {
		return unknownValue()
	}
	whole := len(list) > 1 && end(list) == len(list)-1
	inner := list[1:max(1, len(list)-1)]
	switch first := list[0]; {
	case len(list) == 1 && first.Type == hcltoken.TokenNumberLit:
		return scalar('n', string(first.Bytes), typed)
	case len(list) == 2 && first.Type == hcltoken.TokenMinus && list[1].Type == hcltoken.TokenNumberLit:
		return scalar('n', "-"+string(list[1].Bytes), typed)
	case len(list) == 1 && first.Type == hcltoken.TokenIdent:
		switch word := string(first.Bytes); word {
		case "true", "false":
			return scalar('b', word, typed)
		case "null":
			return nothing
		}
	case first.Type == hcltoken.TokenOQuote && whole:
		prefix := ""
		if rest, ok := cutLeading(inner); ok {
			inner, prefix = rest, "<<"
		}
		if text, ok := plainTokens(inner); ok {
			return scalar('s', prefix+unescape(text), typed)
		}
		if len(inner) > 2 && inner[0].Type == hcltoken.TokenTemplateInterp && end(inner) == len(inner)-1 {
			return build(inner[1:len(inner)-1], typed, depth+1) // "${a.b}" is a.b itself
		}
	case first.Type == hcltoken.TokenOHeredoc && whole && !bytes.HasPrefix(first.Bytes, []byte("<<-")):
		if text, ok := plainTokens(inner); ok {
			return scalar('s', string(text), typed)
		}
	case first.Type == hcltoken.TokenOBrack && whole && !startsWithFor(inner):
		var items []value
		for _, item := range split(inner, false) {
			items = append(items, build(item, true, depth+1))
		}
		return join(sequence, items)
	case first.Type == hcltoken.TokenOBrace && whole && !startsWithFor(inner):
		var b bodyBuilder
		for _, entry := range split(inner, true) {
			key, rest, ok := entryKey(entry)
			if !ok {
				return unknownValue()
			}
			v := build(rest, true, depth+1)
			v.name = key
			b.list = append(b.list, v)
		}
		return join(fields, b.entries())
	}
	return refer(list, typed)
}

// An import writes a text that starts with "<<" like this, so that it does not
// look like a heredoc. The template always has the same value.
const leadingHeredoc = "%{if true}<<%{endif}"

func cutLeading(list []hcltoken.Token) ([]hcltoken.Token, bool) {
	want := strings.ReplaceAll(leadingHeredoc, " ", "") // tokens have no spaces
	for i, t := range list {
		rest, ok := strings.CutPrefix(want, unescape(t.Bytes))
		if !ok {
			break
		}
		if want = rest; want == "" {
			return list[i+1:], true
		}
	}
	return nil, false
}

// end returns the index of the token that closes the first one, or -1.
func end(list []hcltoken.Token) int {
	var stack []hcltoken.TokenType
	for i, t := range list {
		if want := closing(t.Type); want != 0 {
			stack = append(stack, want)
		} else if len(stack) != 0 && t.Type == stack[len(stack)-1] {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			if i == 0 {
				return -1
			}
			return i
		}
	}
	return -1
}

// plainTokens returns the text between two quotes unless it has a template.
//
//go:noinline
func plainTokens(list []hcltoken.Token) (text []byte, ok bool) {
	for _, t := range list {
		if closing(t.Type) != 0 || isClosing(t.Type) {
			return nil, false
		}
		text = append(text, t.Bytes...)
	}
	return text, true
}

// unescape reads a quoted text. Go knows all escapes of HCL. The escape of a
// template stays, because each text with one has it.
func unescape(text []byte) string {
	if bytes.IndexByte(text, '\\') >= 0 {
		if plain, err := strconv.Unquote(`"` + string(text) + `"`); err == nil {
			return plain
		}
	}
	return string(text)
}

func startsWithFor(list []hcltoken.Token) bool {
	i := slices.IndexFunc(list, func(t hcltoken.Token) bool { return t.Type != hcltoken.TokenNewline })
	return i >= 0 && string(list[i].Bytes) == "for"
}

// split cuts the entries of a list or, with lines, of an object.
func split(list []hcltoken.Token, lines bool) (entries [][]hcltoken.Token) {
	add := func(entry []hcltoken.Token) {
		if slices.ContainsFunc(entry, func(t hcltoken.Token) bool { return t.Type != hcltoken.TokenNewline }) {
			entries = append(entries, entry)
		}
	}
	depth, start := 0, 0
	for i, t := range list {
		switch {
		case closing(t.Type) != 0:
			depth++
		case isClosing(t.Type):
			depth--
		case depth == 0 && (t.Type == hcltoken.TokenComma || lines && t.Type == hcltoken.TokenNewline):
			add(list[start:i])
			start = i + 1
		}
	}
	add(list[start:])
	return entries
}

// entryKey reads the literal key of an object entry.
func entryKey(entry []hcltoken.Token) (key string, rest []hcltoken.Token, ok bool) {
	for len(entry) != 0 && entry[0].Type == hcltoken.TokenNewline {
		entry = entry[1:]
	}
	n := 1
	switch entry[0].Type {
	case hcltoken.TokenIdent, hcltoken.TokenNumberLit:
		key = string(entry[0].Bytes)
	case hcltoken.TokenOQuote:
		last := end(entry)
		if last < 0 {
			return "", nil, false
		}
		text, plain := plainTokens(entry[1:last])
		if !plain {
			return "", nil, false
		}
		key, n = unescape(text), last+1
	default:
		return "", nil, false
	}
	if n >= len(entry) || entry[n].Type != hcltoken.TokenEqual && entry[n].Type != hcltoken.TokenColon {
		return "", nil, false
	}
	return key, entry[n+1:], true
}

// refer keeps the text of a reference to a resource or a data source. The value
// of everything else can change with the same text: a variable has a default
// elsewhere, and a function can read a file.
func refer(list []hcltoken.Token, typed bool) value {
	text := addressOf(list)
	root, _, _ := strings.Cut(text, ".")
	if text == "" || root != "data" && strings.IndexByte(root, '_') <= 0 || mayBeNull(list) {
		return unknownValue()
	}
	return value{parts: &parts{form: reference, open: true, typed: typed, text: text}}
}

// buildJSON does the same for the JSON syntax. Blocks look like lists there.
func buildJSON(raw jsontext.Value, typed bool, depth int) value {
	if depth > maxDepth {
		return unknownValue()
	}
	switch raw.Kind() {
	case jsontext.KindNull:
		return nothing
	case jsontext.KindTrue, jsontext.KindFalse:
		return scalar('b', string(raw), typed)
	case jsontext.KindNumber:
		return scalar('n', string(raw), typed)
	case jsontext.KindString:
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return unknownValue()
		}
		if rest, ok := strings.CutPrefix(text, leadingHeredoc); ok {
			text = "<<" + rest
		}
		if !hasTemplate(text) {
			return scalar('s', text, typed)
		}
		if inner, ok := strings.CutPrefix(text, "${"); ok && strings.HasSuffix(inner, "}") {
			if list, ok := hcltoken.Lex([]byte(inner[:len(inner)-1])); ok && len(list) > 1 {
				return refer(list[:len(list)-1], typed) // without the end of the file
			}
		}
	case jsontext.KindBeginArray:
		var items []jsontext.Value
		if json.Unmarshal(raw, &items) != nil {
			return unknownValue()
		}
		list := make([]value, len(items))
		for i, item := range items {
			list[i] = buildJSON(item, true, depth+1)
		}
		return join(sequence, list)
	case jsontext.KindBeginObject:
		var entries map[string]jsontext.Value
		if json.Unmarshal(raw, &entries) != nil {
			return unknownValue()
		}
		var b bodyBuilder
		for name, entry := range entries {
			if hasTemplate(name) {
				return unknownValue()
			}
			v := buildJSON(entry, true, depth+1)
			v.name = name
			b.list = append(b.list, v)
		}
		return join(fields, b.entries())
	}
	return unknownValue()
}

// hasTemplate reports a template that is not escaped.
func hasTemplate(text string) bool {
	text = strings.NewReplacer("$${", "", "%%{", "").Replace(text)
	return strings.Contains(text, "${") || strings.Contains(text, "%{")
}
