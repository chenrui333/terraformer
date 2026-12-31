// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"bufio"
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/hcltoken"
)

// A resourceBlock has the names in a resource and hashes of its values.
type resourceBlock struct {
	typ, name string
	provider  string // the provider argument, such as aws.west
	root      int32
	json      bool     // the syntax does not tell blocks from lists
	args      []value  // by name
	ignored   []string // by lifecycle.ignore_changes
	ignoreAll bool
	// open lists arguments whose presence only Terraform can decide.
	open []string
	// keys has the literal keys of watched maps. It lacks other expressions.
	keys map[string][]string
}

// A fragment is what one part of a configuration file declares.
type fragment struct {
	resources  []resourceBlock
	moved      [][2]string
	removed    []removal
	imports    []importBlock
	references []string
	providers  []requirement
	modules    int
	unknown    int // declarations that this reader does not understand
}

// An importBlock has a literal ID. The hashes are of the ID and of its parts,
// because an import often needs the ID of a parent in front of that in state.
type importBlock struct {
	to  string
	ids []uint64
}

func importIDs(id string) []uint64 {
	ids := []uint64{hashText(id)}
	for i, c := range id {
		if strings.ContainsRune("/:,|#;", c) && i+1 < len(id) {
			ids = append(ids, hashText(id[:i]), hashText(id[i+1:]))
		}
	}
	return ids
}

// A requirement is an entry of required_providers.
type requirement struct{ name, source, version string }

// A removal is a removed block. Terraform destroys the object unless the block
// says otherwise. OpenTofu keeps it by default.
type removal struct {
	from string
	keep bool
}

// Terraform has no blocks this deep. Without a bound, a damaged file could
// overflow the stack.
const maxDepth = 100

var (
	errConfig = errors.New("configuration cannot be read")
	errDepth  = errors.New("blocks are too deep")
)

// readConfig passes on one or a few blocks at a time. Generated files can have
// 100,000 of them, and the HCL parser would add half a megabyte to the binary,
// so this reads tokens. What they do not decide counts as unknown or fails.
func readConfig(src io.Reader, visit func(*fragment)) error {
	in := bufio.NewReaderSize(src, 64<<10)
	var part []byte
	next := 0 // do not try a shorter part again
	for {
		line, err := in.ReadSlice('\n')
		part = append(part, line...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		last := errors.Is(err, io.EOF)
		if err != nil && !last {
			return errConfig
		}
		// Such a line can also be inside of a heredoc or a comment. Then the
		// part has no meaning yet, and grows.
		if !last && (len(part) < next || !bytes.Equal(bytes.TrimRight(line, "\r\n"), []byte("}")) || !startsLine(part, len(line))) {
			continue
		}
		var f fragment
		err = f.parse(part)
		switch {
		case err == nil:
			visit(&f)
			part, next = part[:0], 0
		case last || errors.Is(err, errDepth): // more text cannot help
			return errConfig
		default:
			next = 2 * len(part)
		}
		if last {
			return nil
		}
	}
}

// startsLine reports that the last n bytes are a whole line.
func startsLine(part []byte, n int) bool { return n == len(part) || part[len(part)-n-1] == '\n' }

type tokens struct {
	list  []hcltoken.Token
	f     *fragment
	depth int
}

func (f *fragment) parse(data []byte) error {
	list, ok := hcltoken.Lex(data)
	if !ok {
		return errConfig
	}
	// Only a comment that ends its line separates arguments.
	kept := list[:0]
	for _, t := range list {
		if t.Type == hcltoken.TokenComment {
			if !bytes.HasSuffix(t.Bytes, []byte("\n")) {
				continue
			}
			t.Type = hcltoken.TokenNewline
		}
		kept = append(kept, t)
	}
	p := tokens{list: kept, f: f}
	for {
		p.skipNewlines()
		if p.peek() == hcltoken.TokenEOF {
			return nil
		}
		if err := p.topLevel(); err != nil {
			return err
		}
	}
}

func (p *tokens) peek() hcltoken.TokenType {
	if len(p.list) == 0 {
		return hcltoken.TokenEOF
	}
	return p.list[0].Type
}

//go:noinline
func (p *tokens) take() hcltoken.Token {
	if len(p.list) == 0 {
		return hcltoken.Token{Type: hcltoken.TokenEOF}
	}
	t := p.list[0]
	p.list = p.list[1:]
	return t
}

func (p *tokens) skipNewlines() {
	for p.peek() == hcltoken.TokenNewline {
		p.take()
	}
}

// header reads the kind and labels of a block, up to its brace. An argument
// has no labels, and ok is false.
func (p *tokens) header() (kind string, labels []string, ok bool, err error) {
	t := p.take()
	if t.Type != hcltoken.TokenIdent {
		return "", nil, false, errConfig
	}
	kind = string(t.Bytes)
	if p.peek() == hcltoken.TokenEqual {
		p.take()
		return kind, nil, false, nil
	}
	for {
		switch t := p.take(); t.Type {
		case hcltoken.TokenIdent:
			labels = append(labels, string(t.Bytes))
		case hcltoken.TokenOQuote:
			label, ok := p.literal()
			if !ok {
				return "", nil, false, errConfig
			}
			labels = append(labels, label)
		case hcltoken.TokenOBrace:
			return kind, labels, true, nil
		default:
			return "", nil, false, errConfig
		}
	}
}

// literal reads a quoted text without templates, after its quote.
func (p *tokens) literal() (string, bool) {
	var text []byte
	for {
		switch t := p.take(); t.Type {
		case hcltoken.TokenQuotedLit:
			text = append(text, t.Bytes...)
		case hcltoken.TokenCQuote:
			if bytes.Contains(text, []byte("$${")) || bytes.Contains(text, []byte("%%{")) {
				return "", false
			}
			if !bytes.ContainsRune(text, '\\') {
				return string(text), true
			}
			// Generated files have ">" as an escape. Go knows all escapes of HCL.
			plain, err := strconv.Unquote(`"` + string(text) + `"`)
			return plain, err == nil
		default:
			return "", false
		}
	}
}

func (p *tokens) topLevel() error {
	kind, labels, block, err := p.header()
	if err != nil || !block {
		return errConfig // Terraform has no top-level arguments.
	}
	switch kind {
	case "resource":
		if len(labels) != 2 {
			return errConfig
		}
		r := resourceBlock{typ: labels[0], name: labels[1]}
		if err := p.resource(&r); err != nil {
			return err
		}
		p.f.resources = append(p.f.resources, r)
		return nil
	case "moved", "removed":
		var from, to string
		keep := false
		err := p.body(func(name string, _ []string, block bool) error {
			if block && name == "lifecycle" {
				return p.body(func(name string, _ []string, block bool) error {
					if block {
						return p.skipBody()
					}
					e, err := p.expression(false)
					keep = keep || name == "destroy" && e.word == "false"
					return err
				})
			}
			if block {
				return p.skipBody()
			}
			e, err := p.expression(false)
			switch name {
			case "from":
				from = e.address
			case "to":
				to = e.address
			}
			return err
		})
		switch {
		case err != nil:
		case kind == "moved" && from != "" && to != "":
			p.f.moved = append(p.f.moved, [2]string{from, to})
		case kind == "removed" && from != "":
			p.f.removed = append(p.f.removed, removal{from, keep})
		default:
			p.f.unknown++
		}
		return err
	case "terraform":
		return p.body(func(name string, _ []string, block bool) error {
			switch {
			case block && name == "required_providers":
				return p.body(func(name string, _ []string, block bool) error {
					if block {
						return errConfig
					}
					return p.requirement(name)
				})
			case block:
				return p.skipBody()
			}
			_, err := p.expression(false)
			return err
		})
	case "module":
		p.f.modules++
	case "import":
		// Terraform adopts the object instead of creating it.
		var b importBlock
		err := p.body(func(name string, _ []string, block bool) error {
			if block {
				return p.skipBody()
			}
			e, err := p.expression(false)
			switch name {
			case "to":
				b.to = e.address
			case "id":
				if text, ok := e.literal(); ok {
					b.ids = importIDs(text)
				}
			}
			return err
		})
		if b.ids != nil && b.to != "" {
			p.f.imports = append(p.f.imports, b)
		}
		return err
	case "provider", "data", "output", "variable", "locals", "check", "ephemeral":
	default:
		p.f.unknown++
	}
	return p.skipBody()
}

// body calls visit for each argument and nested block, up to the closing brace.
// It rejects a repeated argument, like Terraform.
func (p *tokens) body(visit func(name string, labels []string, block bool) error) error {
	if p.depth++; p.depth > maxDepth {
		return errDepth
	}
	defer func() { p.depth-- }()
	seen := make(map[string]bool)
	for {
		p.skipNewlines()
		if p.peek() == hcltoken.TokenCBrace {
			p.take()
			return p.endOfLine()
		}
		name, labels, block, err := p.header()
		if err != nil {
			return err
		}
		if !block {
			if seen[name] {
				return errConfig
			}
			seen[name] = true
		}
		if err := visit(name, labels, block); err != nil {
			return err
		}
		if !block {
			if err := p.endOfLine(); err != nil {
				return err
			}
		}
	}
}

func (p *tokens) endOfLine() error {
	switch p.peek() {
	case hcltoken.TokenNewline, hcltoken.TokenEOF, hcltoken.TokenCBrace:
		return nil
	}
	return errConfig
}

//go:noinline
func (p *tokens) skipBody() error {
	return p.body(func(_ string, _ []string, block bool) error {
		if block {
			return p.skipBody()
		}
		_, err := p.expression(false)
		return err
	})
}

// Meta-arguments belong to Terraform, not to the provider.
func metaArgument(name string) bool {
	switch name {
	case "count", "for_each", "depends_on", "provider", "lifecycle", "provisioner", "connection":
		return true
	}
	return false
}

func (p *tokens) resource(r *resourceBlock) error {
	var b bodyBuilder
	err := p.body(func(name string, labels []string, block bool) error {
		switch {
		case block && name == "lifecycle":
			return p.body(func(name string, _ []string, block bool) error {
				if block {
					return p.skipBody()
				}
				e, err := p.expression(false)
				if name == "ignore_changes" {
					r.ignored, r.ignoreAll = e.names, e.address == "all"
				}
				return err
			})
		case block && name == "dynamic":
			if len(labels) != 1 {
				return errConfig
			}
			r.open = append(r.open, labels[0])
			return p.skipBody()
		case block && metaArgument(name):
			return p.skipBody()
		case block:
			v, err := p.contents()
			b.block(name, v)
			return err
		}
		e, err := p.expression(watched(r.typ, name) != nil)
		if err == nil && r.argument(name, e) {
			b.argument(name, build(e.tokens, false, 0))
		}
		if name == "provider" {
			r.provider = strings.Trim(addressOf(e.tokens), `"`)
		}
		return err
	})
	r.args = b.entries()
	return err
}

func (r *resourceBlock) has(name string) bool { return find(r.args, name) != nil }

// argument records what is known about the presence of an argument, and reports
// if it has a value to compare.
func (r *resourceBlock) argument(name string, e expression) bool {
	switch {
	case name == "count" || name == "for_each":
		r.open = append(r.open, name)
	case metaArgument(name) || e.null:
	case e.open:
		r.open = append(r.open, name)
	default:
		if e.keys != nil {
			if r.keys == nil {
				r.keys = make(map[string][]string)
			}
			r.keys[name] = e.keys
		}
		return true
	}
	return false
}

// requirement reads one entry of required_providers.
func (p *tokens) requirement(name string) error {
	source, version := name, ""
	if p.peek() == hcltoken.TokenOQuote { // only a version, as before 0.13
		p.take()
		text, ok := p.literal()
		if !ok {
			return errConfig
		}
		p.f.providers = append(p.f.providers, requirement{name, source, text})
		return nil
	}
	if p.take().Type != hcltoken.TokenOBrace {
		return errConfig
	}
	for {
		p.skipNewlines()
		switch t := p.take(); t.Type {
		case hcltoken.TokenComma:
		case hcltoken.TokenCBrace:
			p.f.providers = append(p.f.providers, requirement{name, source, version})
			return nil
		case hcltoken.TokenIdent, hcltoken.TokenOQuote:
			key := string(t.Bytes)
			if t.Type == hcltoken.TokenOQuote {
				key, _ = p.literal()
			}
			if t := p.take().Type; t != hcltoken.TokenEqual && t != hcltoken.TokenColon {
				return errConfig
			}
			if p.peek() != hcltoken.TokenOQuote { // configuration_aliases
				if err := p.nested(); err != nil {
					return err
				}
				continue
			}
			p.take()
			text, ok := p.literal()
			if !ok {
				return errConfig
			}
			switch key {
			case "source":
				source = text
			case "version":
				version = text
			}
		default:
			return errConfig
		}
	}
}

// nested skips a bracketed value.
func (p *tokens) nested() error {
	if closing(p.peek()) == 0 {
		return errConfig
	}
	var stack []hcltoken.TokenType
	for {
		t := p.take()
		if end := closing(t.Type); end != 0 {
			stack = append(stack, end)
		} else if len(stack) != 0 && t.Type == stack[len(stack)-1] {
			if stack = stack[:len(stack)-1]; len(stack) == 0 {
				return nil
			}
		} else if t.Type == hcltoken.TokenEOF || isClosing(t.Type) {
			return errConfig
		}
	}
}

//go:noinline
func closing(t hcltoken.TokenType) hcltoken.TokenType {
	switch t {
	case hcltoken.TokenOBrace:
		return hcltoken.TokenCBrace
	case hcltoken.TokenOBrack:
		return hcltoken.TokenCBrack
	case hcltoken.TokenOParen:
		return hcltoken.TokenCParen
	case hcltoken.TokenOQuote:
		return hcltoken.TokenCQuote
	case hcltoken.TokenOHeredoc:
		return hcltoken.TokenCHeredoc
	case hcltoken.TokenTemplateInterp, hcltoken.TokenTemplateControl:
		return hcltoken.TokenTemplateSeqEnd
	}
	return 0
}

func isClosing(t hcltoken.TokenType) bool {
	switch t {
	case hcltoken.TokenCBrace, hcltoken.TokenCBrack, hcltoken.TokenCParen, hcltoken.TokenCQuote, hcltoken.TokenCHeredoc, hcltoken.TokenTemplateSeqEnd:
		return true
	}
	return false
}

// An expression says what tokens tell about a value.
type expression struct {
	tokens []hcltoken.Token
	null   bool
	// open values can turn out to be null: variables, calls and conditions.
	open    bool
	list    bool
	word    string   // the whole value is one name, such as true
	address string   // the whole value is a.b, module.a.b.c or a.b["key"]
	names   []string // list entries that are only a name
	keys    []string // of an object with literal keys only, not nil then
}

// literal returns a quoted text without templates.
func (e *expression) literal() (string, bool) {
	if len(e.tokens) == 0 || e.tokens[0].Type != hcltoken.TokenOQuote || end(e.tokens) != len(e.tokens)-1 {
		return "", false
	}
	text, ok := plainTokens(e.tokens[1 : len(e.tokens)-1])
	return unescape(text), ok
}

// expression reads the value of an argument, up to the end of its line.
func (p *tokens) expression(wantKeys bool) (expression, error) {
	var e expression
	var stack []hcltoken.TokenType
	list := p.list
	operand := false // the last token at depth 0 ends an operand
	n := 0
	for ; ; n++ {
		if n >= len(list) {
			break
		}
		t := list[n].Type
		if len(stack) == 0 && (t == hcltoken.TokenNewline || t == hcltoken.TokenEOF || t == hcltoken.TokenCBrace) {
			break
		}
		if t == hcltoken.TokenEOF {
			return e, errConfig
		}
		if len(stack) != 0 {
			switch end := closing(t); {
			case end != 0:
				stack = append(stack, end)
			case t == stack[len(stack)-1]:
				stack = stack[:len(stack)-1]
				operand = true
			case isClosing(t):
				return e, errConfig
			}
			continue
		}
		switch t {
		case hcltoken.TokenIdent, hcltoken.TokenNumberLit, hcltoken.TokenOQuote, hcltoken.TokenOHeredoc, hcltoken.TokenOBrace:
			if operand {
				return e, errConfig
			}
			operand = true
		case hcltoken.TokenOBrack, hcltoken.TokenOParen: // also an index or a call
		case hcltoken.TokenMinus:
			operand = false
		case hcltoken.TokenBang:
			if operand {
				return e, errConfig
			}
		case hcltoken.TokenQuestion:
			e.open = true
			fallthrough
		case hcltoken.TokenDot, hcltoken.TokenStar, hcltoken.TokenSlash, hcltoken.TokenPlus, hcltoken.TokenPercent, hcltoken.TokenColon,
			hcltoken.TokenEqualOp, hcltoken.TokenNotEqual, hcltoken.TokenLessThan, hcltoken.TokenLessThanEq,
			hcltoken.TokenGreaterThan, hcltoken.TokenGreaterThanEq, hcltoken.TokenAnd, hcltoken.TokenOr:
			// "a.*" is the one case of two in a row.
			if !operand && (t != hcltoken.TokenStar || n == 0 || list[n-1].Type != hcltoken.TokenDot) {
				return e, errConfig
			}
			operand = t == hcltoken.TokenStar && list[n-1].Type == hcltoken.TokenDot
		default:
			return e, errConfig
		}
		if end := closing(t); end != 0 {
			stack = append(stack, end)
		}
	}
	if len(stack) != 0 || !operand {
		return e, errConfig
	}
	e.tokens = list[:n]
	p.list = list[n:]
	p.references(e.tokens)
	e.describe(e.tokens)
	if wantKeys {
		e.keys = objectKeys(e.tokens)
		e.open = e.open || e.keys == nil && !e.null
	}
	return e, nil
}

// references lists the resources that a value names. An object key or a data
// source has another form.
func (p *tokens) references(value []hcltoken.Token) {
	for i := 0; i+2 < len(value); i++ {
		if value[i].Type == hcltoken.TokenIdent && value[i+1].Type == hcltoken.TokenDot && value[i+2].Type == hcltoken.TokenIdent &&
			(i == 0 || value[i-1].Type != hcltoken.TokenDot) && bytes.IndexByte(value[i].Bytes, '_') > 0 {
			p.f.references = append(p.f.references, string(value[i].Bytes)+"."+string(value[i+2].Bytes))
		}
	}
}

func (e *expression) describe(value []hcltoken.Token) {
	first := value[0].Type
	e.list = first == hcltoken.TokenOBrack
	switch {
	case first == hcltoken.TokenOQuote && len(value) > 2 && value[1].Type == hcltoken.TokenTemplateInterp:
		// "${a.b}" has the value of a.b itself.
		e.open = e.open || mayBeNull(value[2:])
	case first == hcltoken.TokenIdent || first == hcltoken.TokenOParen:
		if len(value) == 1 {
			e.word = string(value[0].Bytes)
			switch e.word {
			case "null":
				e.null = true
				return
			case "true", "false":
				return
			}
		}
		e.open = e.open || mayBeNull(value)
		e.address = addressOf(value)
	}
	if e.list {
		ends := func(t hcltoken.TokenType) bool {
			return t == hcltoken.TokenOBrack || t == hcltoken.TokenCBrack || t == hcltoken.TokenComma || t == hcltoken.TokenNewline
		}
		for i := 1; i+1 < len(value); i++ {
			if value[i].Type == hcltoken.TokenIdent && ends(value[i-1].Type) && ends(value[i+1].Type) && value[i+1].Type != hcltoken.TokenOBrack {
				e.names = append(e.names, string(value[i].Bytes))
			}
		}
	}
}

// mayBeNull accepts only an attribute of a resource or a data source. Imports
// write such references for values that exist.
func mayBeNull(value []hcltoken.Token) bool {
	if len(value) < 3 || value[0].Type != hcltoken.TokenIdent || value[1].Type != hcltoken.TokenDot {
		return true
	}
	root := string(value[0].Bytes)
	if root != "data" && strings.IndexByte(root, '_') <= 0 {
		return true
	}
	return slices.ContainsFunc(value, func(t hcltoken.Token) bool {
		return t.Type == hcltoken.TokenOParen || t.Type == hcltoken.TokenQuestion
	})
}

//go:noinline
func addressOf(value []hcltoken.Token) string {
	var text strings.Builder
	for _, t := range value {
		switch t.Type {
		case hcltoken.TokenIdent, hcltoken.TokenDot, hcltoken.TokenOBrack, hcltoken.TokenCBrack, hcltoken.TokenOQuote, hcltoken.TokenCQuote,
			hcltoken.TokenQuotedLit, hcltoken.TokenNumberLit:
			text.Write(t.Bytes)
		default:
			return ""
		}
	}
	return text.String()
}

// objectKeys returns nil unless every key is literal.
func objectKeys(value []hcltoken.Token) []string {
	if value[0].Type != hcltoken.TokenOBrace {
		return nil
	}
	p := tokens{list: value[1 : len(value)-1]}
	keys := []string{}
	for {
		for p.peek() == hcltoken.TokenNewline || p.peek() == hcltoken.TokenComma {
			p.take()
		}
		t := p.take()
		var key string
		switch t.Type {
		case hcltoken.TokenEOF:
			return keys
		case hcltoken.TokenIdent:
			key = string(t.Bytes)
		case hcltoken.TokenOQuote:
			var ok bool
			if key, ok = p.literal(); !ok {
				return nil
			}
		default:
			return nil
		}
		if t := p.take().Type; t != hcltoken.TokenEqual && t != hcltoken.TokenColon {
			return nil // for example "for key, value in"
		}
		keys = append(keys, key)
		for depth := 0; len(p.list) != 0; p.take() {
			t := p.peek()
			if depth == 0 && (t == hcltoken.TokenNewline || t == hcltoken.TokenComma) {
				break
			}
			if closing(t) != 0 {
				depth++
			} else if isClosing(t) {
				depth--
			}
		}
	}
}

// readJSONConfig reads the JSON syntax. It decodes one resource at a time.
func readJSONConfig(src io.Reader, visit func(*fragment)) error {
	d := jsontext.NewDecoder(src)
	fail := func(err error) error {
		if err != nil {
			return errConfig
		}
		return nil
	}
	err := members(d, func(kind string) error {
		var f fragment
		switch kind {
		case "resource":
			return members(d, func(typ string) error {
				return members(d, func(name string) error {
					r := resourceBlock{typ: typ, name: name, json: true}
					f := fragment{}
					var body map[string]jsontext.Value
					if json.UnmarshalDecode(d, &body) != nil || body == nil {
						return errConfig // a list of bodies is not a generated form
					}
					if err := f.jsonResource(&r, body); err != nil {
						return err
					}
					f.resources = append(f.resources, r)
					visit(&f)
					return nil
				})
			})
		case "terraform":
			raw, err := d.ReadValue()
			if err != nil {
				return err
			}
			f.jsonProviders(raw)
		case "module":
			f.modules++
			if err := d.SkipValue(); err != nil {
				return err
			}
		case "//", "provider", "data", "output", "variable", "locals", "import", "check", "ephemeral":
			return d.SkipValue()
		default: // moved and removed too: no import writes them as JSON
			f.unknown++
			if err := d.SkipValue(); err != nil {
				return err
			}
		}
		visit(&f)
		return nil
	})
	if err != nil {
		return fail(err)
	}
	if _, err := d.ReadToken(); !errors.Is(err, io.EOF) {
		return errConfig
	}
	return nil
}

// members visits the names of an object. The callback reads each value.
func members(d *jsontext.Decoder, visit func(name string) error) error {
	if t, err := d.ReadToken(); err != nil || t.Kind() != jsontext.KindBeginObject {
		return errConfig
	}
	for {
		t, err := d.ReadToken()
		if err != nil {
			return errConfig
		}
		if t.Kind() == jsontext.KindEndObject {
			return nil
		}
		if err := visit(t.String()); err != nil {
			return err
		}
	}
}

func (f *fragment) jsonResource(r *resourceBlock, body map[string]jsontext.Value) error {
	var b bodyBuilder
	for name, raw := range body {
		f.jsonReferences(raw)
		switch name {
		case "//":
		case "dynamic":
			var blocks map[string]jsontext.Value
			if json.Unmarshal(raw, &blocks) != nil {
				return errConfig
			}
			for name := range blocks {
				r.open = append(r.open, name)
			}
		case "lifecycle":
			var options struct {
				Ignore jsontext.Value `json:"ignore_changes"`
			}
			if json.Unmarshal(raw, &options) != nil {
				return errConfig
			}
			if len(options.Ignore) != 0 && json.Unmarshal(options.Ignore, &r.ignored) != nil {
				var all string
				if json.Unmarshal(options.Ignore, &all) != nil || all != "all" {
					return errConfig
				}
				r.ignoreAll = true
			}
		default:
			e := expression{null: raw.Kind() == jsontext.KindNull}
			var text string
			if raw.Kind() == jsontext.KindString {
				if json.Unmarshal(raw, &text) != nil {
					return errConfig
				}
				if strings.HasPrefix(text, "${") {
					list, ok := hcltoken.Lex([]byte(strings.TrimSuffix(text[2:], "}")))
					e.open = !ok || mayBeNull(list)
				}
			}
			if watched(r.typ, name) != nil && !e.null {
				var values map[string]jsontext.Value
				if json.Unmarshal(raw, &values) != nil {
					e.open = true
				} else {
					e.keys = []string{}
					for key := range values {
						e.open = e.open || strings.Contains(key, "${") || strings.Contains(key, "%{")
						e.keys = append(e.keys, key)
					}
				}
			}
			if r.argument(name, e) {
				b.argument(name, buildJSON(raw, false, 0))
			}
			if name == "provider" {
				r.provider = text
			}
		}
	}
	r.args = b.entries()
	slices.Sort(r.open)
	return nil
}

// jsonReferences finds the references in the templates of a value.
func (f *fragment) jsonReferences(raw jsontext.Value) {
	for rest := []byte(raw); ; {
		_, after, ok := bytes.Cut(rest, []byte("${"))
		if !ok {
			return
		}
		inner, _, _ := bytes.Cut(after, []byte("}"))
		list, _ := hcltoken.Lex(inner)
		p := tokens{f: f}
		p.references(list)
		rest = after
	}
}

func (f *fragment) jsonProviders(raw jsontext.Value) {
	// Both a block and a list of blocks are valid.
	list := func(raw jsontext.Value) []map[string]jsontext.Value {
		var one map[string]jsontext.Value
		if json.Unmarshal(raw, &one) == nil {
			return []map[string]jsontext.Value{one}
		}
		var many []map[string]jsontext.Value
		if json.Unmarshal(raw, &many) != nil {
			f.unknown++
		}
		return many
	}
	for _, settings := range list(raw) {
		if settings["required_providers"] == nil {
			continue
		}
		for _, providers := range list(settings["required_providers"]) {
			for name, raw := range providers {
				var p struct{ Source, Version string }
				if json.Unmarshal(raw, &p, json.MatchCaseInsensitiveNames(true)) != nil && json.Unmarshal(raw, &p.Version) != nil {
					f.unknown++
					continue
				}
				if p.Source == "" {
					p.Source = name
				}
				f.providers = append(f.providers, requirement{name, p.Source, p.Version})
			}
		}
	}
}
