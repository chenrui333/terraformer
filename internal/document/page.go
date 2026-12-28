// SPDX-License-Identifier: Apache-2.0

package document

import (
	"bufio"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"fmt"
	"strings"
)

// One file without any reference to another. The policy forbids every request
// and every script but the given one.
//
//go:embed page.html
var shell string

// A Page describes the start of an HTML report. Title and Lead must be fixed
// or consist of tokens. Skip and Script are fixed HTML and may be empty.
type Page struct {
	Title, Skip, Script string
	Lead                []string // the first paragraph is the verdict
}

// Begin writes everything up to the content of the main element.
func (p Page) Begin(d *Document) {
	hash := func(text string) string {
		sum := sha256.Sum256([]byte(text))
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	_, style, _ := strings.Cut(shell, "<style>")
	style, _, _ = strings.Cut(style, "</style>")
	rest := shell
	fill := func(marker string, write func(*bufio.Writer)) {
		var text string
		text, rest, _ = strings.Cut(rest, "<!--"+marker+"-->")
		fmt.Fprint(d, text)
		write(d.Writer)
	}
	title := func(w *bufio.Writer) { fmt.Fprint(w, d.Text(p.Title)) }
	fill("policy", func(w *bufio.Writer) {
		fmt.Fprintf(w, `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src %s; `, hash(style))
		if p.Script != "" {
			fmt.Fprintf(w, "script-src %s; ", hash(p.Script))
		}
		fmt.Fprint(w, `base-uri 'none'; form-action 'none'">`)
	})
	fill("title", title)
	fill("skip", func(w *bufio.Writer) { fmt.Fprint(w, p.Skip) })
	fill("title", title)
	fill("verdict", func(w *bufio.Writer) {
		for i, s := range p.Lead {
			if i == 0 {
				fmt.Fprintf(w, "<p class=\"verdict\">%s</p>\n", d.Text(s))
			} else {
				fmt.Fprintf(w, "<p>%s</p>\n", d.Text(s))
			}
		}
	})
	fmt.Fprint(d, rest)
}
