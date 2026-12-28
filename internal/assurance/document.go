// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"bufio"
	"fmt"
	"strings"
)

// document writes the same text as Markdown or as HTML.
type document struct {
	*bufio.Writer
	html  bool
	items int // bound of each list; JSON always carries every item
	open  bool
}

// text must be fixed or consist of tokens. HTML escapes it once more.
func (d *document) text(s string) string {
	if d.html {
		return escaper.Replace(s)
	}
	return s
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func (d *document) heading(title string) {
	if !d.html {
		fmt.Fprintf(d, "\n## %s\n\n", title)
		return
	}
	d.end()
	id := strings.ReplaceAll(strings.ToLower(title), " ", "-")
	fmt.Fprintf(d, "<section aria-labelledby=\"%s\"><h2 id=\"%s\">%s</h2>\n", id, id, d.text(title))
	d.open = true
}

// end closes the last section.
func (d *document) end() {
	if d.open {
		fmt.Fprint(d, "</section>\n")
	}
	d.open = false
}

func (d *document) paragraph(s string) {
	if d.html {
		fmt.Fprintf(d, "<p>%s</p>\n", d.text(s))
	} else {
		fmt.Fprintf(d, "%s\n\n", s)
	}
}

// note follows a table or a list.
func (d *document) note(s string) {
	if d.html {
		d.paragraph(s)
	} else {
		fmt.Fprintf(d, "\n%s\n", s)
	}
}

// table names its rows by their first cell.
func (d *document) table(caption string, head []string, rows [][]string) {
	if !d.html {
		fmt.Fprintf(d, "| %s |\n|%s\n", strings.Join(head, " | "), strings.Repeat("---|", len(head)))
		for _, row := range rows {
			fmt.Fprintf(d, "| %s |\n", strings.Join(row, " | "))
		}
		return
	}
	fmt.Fprintf(d, "<div class=\"scroll\"><table><caption>%s</caption><thead><tr>", d.text(caption))
	for _, cell := range head {
		fmt.Fprintf(d, "<th scope=\"col\">%s</th>", d.text(cell))
	}
	fmt.Fprint(d, "</tr></thead><tbody>\n")
	for _, row := range rows {
		for i, cell := range row {
			if i == 0 {
				fmt.Fprintf(d, "<tr><th scope=\"row\">%s</th>", d.text(cell))
			} else {
				fmt.Fprintf(d, "<td>%s</td>", d.text(cell))
			}
		}
		fmt.Fprint(d, "</tr>\n")
	}
	fmt.Fprint(d, "</tbody></table></div>\n")
}

// bullets writes the first of count lines and says how many it left out.
func (d *document) bullets(count int, line func(int) string) {
	if d.html {
		fmt.Fprint(d, "<ul>\n")
	}
	item := func(s string) {
		if d.html {
			fmt.Fprintf(d, "<li>%s</li>\n", d.text(s))
		} else {
			fmt.Fprintf(d, "- %s\n", s)
		}
	}
	for i := range min(count, d.items) {
		item(line(i))
	}
	if more := count - d.items; more > 0 {
		item(fmt.Sprintf("%d more in the JSON report", more))
	}
	if d.html {
		fmt.Fprint(d, "</ul>\n")
	}
}

func section[T any](d *document, title string, items []T, line func(T) string) {
	if len(items) > 0 {
		d.heading(title)
		d.bullets(len(items), func(i int) string { return line(items[i]) })
	}
}
