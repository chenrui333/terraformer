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

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// A resourceBlock has the names in a resource, never its values.
type resourceBlock struct {
	typ, name string
	root      int32
	args      []string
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
	imports    []string // addresses with a literal ID
	references []string
	providers  [][2]string // source or name, version constraint
	modules    int
	unknown    int // declarations that this reader does not understand
}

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
	list  []hclsyntax.Token
	f     *fragment
	depth int
}

func (f *fragment) parse(data []byte) error {
	list, diags := hclsyntax.LexConfig(data, "", hcl.InitialPos)
	if diags.HasErrors() {
		return errConfig
	}
	// Only a comment that ends its line separates arguments.
	kept := list[:0]
	for _, t := range list {
		if t.Type == hclsyntax.TokenComment {
			if !bytes.HasSuffix(t.Bytes, []byte("\n")) {
				continue
			}
			t.Type = hclsyntax.TokenNewline
		}
		kept = append(kept, t)
	}
	p := tokens{list: kept, f: f}
	for {
		p.skipNewlines()
		if p.peek() == hclsyntax.TokenEOF {
			return nil
		}
		if err := p.topLevel(); err != nil {
			return err
		}
	}
}

func (p *tokens) peek() hclsyntax.TokenType {
	if len(p.list) == 0 {
		return hclsyntax.TokenEOF
	}
	return p.list[0].Type
}

func (p *tokens) take() hclsyntax.Token {
	if len(p.list) == 0 {
		return hclsyntax.Token{Type: hclsyntax.TokenEOF}
	}
	t := p.list[0]
	p.list = p.list[1:]
	return t
}

func (p *tokens) skipNewlines() {
	for p.peek() == hclsyntax.TokenNewline {
		p.take()
	}
}

// header reads the kind and labels of a block, up to its brace. An argument
// has no labels, and ok is false.
func (p *tokens) header() (kind string, labels []string, ok bool, err error) {
	t := p.take()
	if t.Type != hclsyntax.TokenIdent {
		return "", nil, false, errConfig
	}
	kind = string(t.Bytes)
	if p.peek() == hclsyntax.TokenEqual {
		p.take()
		return kind, nil, false, nil
	}
	for {
		switch t := p.take(); t.Type {
		case hclsyntax.TokenIdent:
			labels = append(labels, string(t.Bytes))
		case hclsyntax.TokenOQuote:
			label, ok := p.literal()
			if !ok {
				return "", nil, false, errConfig
			}
			labels = append(labels, label)
		case hclsyntax.TokenOBrace:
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
		case hclsyntax.TokenQuotedLit:
			text = append(text, t.Bytes...)
		case hclsyntax.TokenCQuote:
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
		var to string
		literal := false
		err := p.body(func(name string, _ []string, block bool) error {
			if block {
				return p.skipBody()
			}
			quoted := p.peek() == hclsyntax.TokenOQuote
			e, err := p.expression(false)
			switch name {
			case "to":
				to = e.address
			case "id":
				literal = quoted && !e.open
			}
			return err
		})
		if literal && to != "" {
			p.f.imports = append(p.f.imports, to)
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
		if p.peek() == hclsyntax.TokenCBrace {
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
	case hclsyntax.TokenNewline, hclsyntax.TokenEOF, hclsyntax.TokenCBrace:
		return nil
	}
	return errConfig
}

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
	return p.body(func(name string, labels []string, block bool) error {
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
		case block:
			if !metaArgument(name) {
				r.args = append(r.args, name)
			}
			return p.skipBody()
		}
		e, err := p.expression(watched(r.typ, name) != nil)
		if err == nil {
			r.argument(name, e)
		}
		return err
	})
}

// argument records an argument by what is known about its value.
func (r *resourceBlock) argument(name string, e expression) {
	switch {
	case name == "count" || name == "for_each":
		r.open = append(r.open, name)
	case metaArgument(name) || e.null:
	case e.open:
		r.open = append(r.open, name)
	default:
		r.args = append(r.args, name)
		if e.keys != nil {
			if r.keys == nil {
				r.keys = make(map[string][]string)
			}
			r.keys[name] = e.keys
		}
	}
}

// requirement reads one entry of required_providers.
func (p *tokens) requirement(name string) error {
	source, version := name, ""
	if p.peek() == hclsyntax.TokenOQuote { // only a version, as before 0.13
		p.take()
		text, ok := p.literal()
		if !ok {
			return errConfig
		}
		p.f.providers = append(p.f.providers, [2]string{source, text})
		return nil
	}
	if p.take().Type != hclsyntax.TokenOBrace {
		return errConfig
	}
	for {
		p.skipNewlines()
		switch t := p.take(); t.Type {
		case hclsyntax.TokenComma:
		case hclsyntax.TokenCBrace:
			p.f.providers = append(p.f.providers, [2]string{source, version})
			return nil
		case hclsyntax.TokenIdent, hclsyntax.TokenOQuote:
			key := string(t.Bytes)
			if t.Type == hclsyntax.TokenOQuote {
				key, _ = p.literal()
			}
			if t := p.take().Type; t != hclsyntax.TokenEqual && t != hclsyntax.TokenColon {
				return errConfig
			}
			if p.peek() != hclsyntax.TokenOQuote { // configuration_aliases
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
	var stack []hclsyntax.TokenType
	for {
		t := p.take()
		if end := closing(t.Type); end != 0 {
			stack = append(stack, end)
		} else if len(stack) != 0 && t.Type == stack[len(stack)-1] {
			if stack = stack[:len(stack)-1]; len(stack) == 0 {
				return nil
			}
		} else if t.Type == hclsyntax.TokenEOF || isClosing(t.Type) {
			return errConfig
		}
	}
}

func closing(t hclsyntax.TokenType) hclsyntax.TokenType {
	switch t {
	case hclsyntax.TokenOBrace:
		return hclsyntax.TokenCBrace
	case hclsyntax.TokenOBrack:
		return hclsyntax.TokenCBrack
	case hclsyntax.TokenOParen:
		return hclsyntax.TokenCParen
	case hclsyntax.TokenOQuote:
		return hclsyntax.TokenCQuote
	case hclsyntax.TokenOHeredoc:
		return hclsyntax.TokenCHeredoc
	case hclsyntax.TokenTemplateInterp, hclsyntax.TokenTemplateControl:
		return hclsyntax.TokenTemplateSeqEnd
	}
	return 0
}

func isClosing(t hclsyntax.TokenType) bool {
	switch t {
	case hclsyntax.TokenCBrace, hclsyntax.TokenCBrack, hclsyntax.TokenCParen, hclsyntax.TokenCQuote, hclsyntax.TokenCHeredoc, hclsyntax.TokenTemplateSeqEnd:
		return true
	}
	return false
}

// An expression says what tokens tell about a value.
type expression struct {
	null bool
	// open values can turn out to be null: variables, calls and conditions.
	open    bool
	list    bool
	word    string   // the whole value is one name, such as true
	address string   // the whole value is a.b, module.a.b.c or a.b["key"]
	names   []string // list entries that are only a name
	keys    []string // of an object with literal keys only, not nil then
}

// expression reads the value of an argument, up to the end of its line.
func (p *tokens) expression(wantKeys bool) (expression, error) {
	var e expression
	var stack []hclsyntax.TokenType
	list := p.list
	operand := false // the last token at depth 0 ends an operand
	n := 0
	for ; ; n++ {
		if n >= len(list) {
			break
		}
		t := list[n].Type
		if len(stack) == 0 && (t == hclsyntax.TokenNewline || t == hclsyntax.TokenEOF || t == hclsyntax.TokenCBrace) {
			break
		}
		if t == hclsyntax.TokenEOF {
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
		case hclsyntax.TokenIdent, hclsyntax.TokenNumberLit, hclsyntax.TokenOQuote, hclsyntax.TokenOHeredoc, hclsyntax.TokenOBrace:
			if operand {
				return e, errConfig
			}
			operand = true
		case hclsyntax.TokenOBrack, hclsyntax.TokenOParen: // also an index or a call
		case hclsyntax.TokenMinus:
			operand = false
		case hclsyntax.TokenBang:
			if operand {
				return e, errConfig
			}
		case hclsyntax.TokenQuestion:
			e.open = true
			fallthrough
		case hclsyntax.TokenDot, hclsyntax.TokenStar, hclsyntax.TokenSlash, hclsyntax.TokenPlus, hclsyntax.TokenPercent, hclsyntax.TokenColon,
			hclsyntax.TokenEqualOp, hclsyntax.TokenNotEqual, hclsyntax.TokenLessThan, hclsyntax.TokenLessThanEq,
			hclsyntax.TokenGreaterThan, hclsyntax.TokenGreaterThanEq, hclsyntax.TokenAnd, hclsyntax.TokenOr:
			// "a.*" is the one case of two in a row.
			if !operand && (t != hclsyntax.TokenStar || n == 0 || list[n-1].Type != hclsyntax.TokenDot) {
				return e, errConfig
			}
			operand = t == hclsyntax.TokenStar && list[n-1].Type == hclsyntax.TokenDot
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
	value := list[:n]
	p.list = list[n:]
	p.references(value)
	e.describe(value)
	if wantKeys {
		e.keys = objectKeys(value)
		e.open = e.open || e.keys == nil && !e.null
	}
	return e, nil
}

// references lists the resources that a value names. An object key or a data
// source has another form.
func (p *tokens) references(value []hclsyntax.Token) {
	for i := 0; i+2 < len(value); i++ {
		if value[i].Type == hclsyntax.TokenIdent && value[i+1].Type == hclsyntax.TokenDot && value[i+2].Type == hclsyntax.TokenIdent &&
			(i == 0 || value[i-1].Type != hclsyntax.TokenDot) && bytes.IndexByte(value[i].Bytes, '_') > 0 {
			p.f.references = append(p.f.references, string(value[i].Bytes)+"."+string(value[i+2].Bytes))
		}
	}
}

func (e *expression) describe(value []hclsyntax.Token) {
	first := value[0].Type
	e.list = first == hclsyntax.TokenOBrack
	switch {
	case first == hclsyntax.TokenOQuote && len(value) > 2 && value[1].Type == hclsyntax.TokenTemplateInterp:
		// "${a.b}" has the value of a.b itself.
		e.open = e.open || mayBeNull(value[2:])
	case first == hclsyntax.TokenIdent || first == hclsyntax.TokenOParen:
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
		ends := func(t hclsyntax.TokenType) bool {
			return t == hclsyntax.TokenOBrack || t == hclsyntax.TokenCBrack || t == hclsyntax.TokenComma || t == hclsyntax.TokenNewline
		}
		for i := 1; i+1 < len(value); i++ {
			if value[i].Type == hclsyntax.TokenIdent && ends(value[i-1].Type) && ends(value[i+1].Type) && value[i+1].Type != hclsyntax.TokenOBrack {
				e.names = append(e.names, string(value[i].Bytes))
			}
		}
	}
}

// mayBeNull accepts only an attribute of a resource or a data source. Imports
// write such references for values that exist.
func mayBeNull(value []hclsyntax.Token) bool {
	if len(value) < 3 || value[0].Type != hclsyntax.TokenIdent || value[1].Type != hclsyntax.TokenDot {
		return true
	}
	root := string(value[0].Bytes)
	if root != "data" && strings.IndexByte(root, '_') <= 0 {
		return true
	}
	return slices.ContainsFunc(value, func(t hclsyntax.Token) bool {
		return t.Type == hclsyntax.TokenOParen || t.Type == hclsyntax.TokenQuestion
	})
}

func addressOf(value []hclsyntax.Token) string {
	var text strings.Builder
	for _, t := range value {
		switch t.Type {
		case hclsyntax.TokenIdent, hclsyntax.TokenDot, hclsyntax.TokenOBrack, hclsyntax.TokenCBrack, hclsyntax.TokenOQuote, hclsyntax.TokenCQuote,
			hclsyntax.TokenQuotedLit, hclsyntax.TokenNumberLit:
			text.Write(t.Bytes)
		default:
			return ""
		}
	}
	return text.String()
}

// objectKeys returns nil unless every key is literal.
func objectKeys(value []hclsyntax.Token) []string {
	if value[0].Type != hclsyntax.TokenOBrace {
		return nil
	}
	p := tokens{list: value[1 : len(value)-1]}
	keys := []string{}
	for {
		for p.peek() == hclsyntax.TokenNewline || p.peek() == hclsyntax.TokenComma {
			p.take()
		}
		t := p.take()
		var key string
		switch t.Type {
		case hclsyntax.TokenEOF:
			return keys
		case hclsyntax.TokenIdent:
			key = string(t.Bytes)
		case hclsyntax.TokenOQuote:
			var ok bool
			if key, ok = p.literal(); !ok {
				return nil
			}
		default:
			return nil
		}
		if t := p.take().Type; t != hclsyntax.TokenEqual && t != hclsyntax.TokenColon {
			return nil // for example "for key, value in"
		}
		keys = append(keys, key)
		for depth := 0; len(p.list) != 0; p.take() {
			t := p.peek()
			if depth == 0 && (t == hclsyntax.TokenNewline || t == hclsyntax.TokenComma) {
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
					r := resourceBlock{typ: typ, name: name}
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
					list, diags := hclsyntax.LexExpression([]byte(strings.TrimSuffix(text[2:], "}")), "", hcl.InitialPos)
					e.open = diags.HasErrors() || mayBeNull(list)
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
			r.argument(name, e)
		}
	}
	slices.Sort(r.args)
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
		list, _ := hclsyntax.LexExpression(inner, "", hcl.InitialPos)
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
				f.providers = append(f.providers, [2]string{p.Source, p.Version})
			}
		}
	}
}
