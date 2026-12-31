// SPDX-License-Identifier: Apache-2.0

// Package document writes redacted reports as Markdown or as one HTML page.
package document

import (
	"bufio"
	"errors"
	"fmt"
	"strings"
)

// Document writes the same text as Markdown or as HTML.
type Document struct {
	*bufio.Writer
	HTML  bool
	Items int // bound of each list; JSON always carries every item
	open  bool
}

// Text must be fixed or consist of tokens. HTML escapes it once more.
func (d *Document) Text(s string) string {
	if d.HTML {
		return escaper.Replace(s)
	}
	return s
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func (d *Document) Heading(title string) {
	if !d.HTML {
		fmt.Fprintf(d, "\n## %s\n\n", title)
		return
	}
	d.End()
	id := strings.ReplaceAll(strings.ToLower(title), " ", "-")
	fmt.Fprintf(d, "<section aria-labelledby=\"%s\"><h2 id=\"%s\">%s</h2>\n", id, id, d.Text(title))
	d.open = true
}

// End closes the last section.
func (d *Document) End() {
	if d.open {
		fmt.Fprint(d, "</section>\n")
	}
	d.open = false
}

func (d *Document) Paragraph(s string) {
	if d.HTML {
		fmt.Fprintf(d, "<p>%s</p>\n", d.Text(s))
	} else {
		fmt.Fprintf(d, "%s\n\n", s)
	}
}

// Note follows a table or a list.
func (d *Document) Note(s string) {
	if d.HTML {
		d.Paragraph(s)
	} else {
		fmt.Fprintf(d, "\n%s\n", s)
	}
}

// Table names its rows by their first cell.
func (d *Document) Table(caption string, head []string, rows [][]string) {
	if !d.HTML {
		fmt.Fprintf(d, "| %s |\n|%s\n", strings.Join(head, " | "), strings.Repeat("---|", len(head)))
		for _, row := range rows {
			fmt.Fprintf(d, "| %s |\n", strings.Join(row, " | "))
		}
		return
	}
	fmt.Fprintf(d, "<div class=\"scroll\"><table><caption>%s</caption><thead><tr>", d.Text(caption))
	for _, cell := range head {
		fmt.Fprintf(d, "<th scope=\"col\">%s</th>", d.Text(cell))
	}
	fmt.Fprint(d, "</tr></thead><tbody>\n")
	for _, row := range rows {
		for i, cell := range row {
			if i == 0 {
				fmt.Fprintf(d, "<tr><th scope=\"row\">%s</th>", d.Text(cell))
			} else {
				fmt.Fprintf(d, "<td>%s</td>", d.Text(cell))
			}
		}
		fmt.Fprint(d, "</tr>\n")
	}
	fmt.Fprint(d, "</tbody></table></div>\n")
}

// Bullets writes the first of count lines and says how many it left out.
func (d *Document) Bullets(count int, line func(int) string) {
	if d.HTML {
		fmt.Fprint(d, "<ul>\n")
	}
	item := func(s string) {
		if d.HTML {
			fmt.Fprintf(d, "<li>%s</li>\n", d.Text(s))
		} else {
			fmt.Fprintf(d, "- %s\n", s)
		}
	}
	for i := range min(count, d.Items) {
		item(line(i))
	}
	if more := count - d.Items; more > 0 {
		item(fmt.Sprintf("%d more in the JSON report", more))
	}
	if d.HTML {
		fmt.Fprint(d, "</ul>\n")
	}
}

func Section[T any](d *Document, title string, items []T, line func(T) string) {
	if len(items) > 0 {
		d.Heading(title)
		d.Bullets(len(items), func(i int) string { return line(items[i]) })
	}
}

// Token keeps a code readable and inert: nothing else can open a link, tag,
// mention, code span or table cell in rendered Markdown.
//
//go:noinline
func Token(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' {
			return c
		}
		return '?'
	}, s)
}

func Tokens(list []string) string {
	safe := make([]string, len(list))
	for i, s := range list {
		safe[i] = Token(s)
	}
	return strings.Join(safe, ", ")
}

// CheckFormat rejects an unknown format before any evidence is read.
func CheckFormat(format string) error {
	if format != "json" && format != "markdown" && format != "html" {
		return errors.New("--format must be json, markdown or html")
	}
	return nil
}
