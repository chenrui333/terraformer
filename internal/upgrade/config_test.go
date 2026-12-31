// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

func collect(t *testing.T, text string, json bool) (fragment, error) {
	t.Helper()
	var all fragment
	read := readConfig
	if json {
		read = readJSONConfig
	}
	err := read(strings.NewReader(text), func(f *fragment) {
		all.resources = append(all.resources, f.resources...)
		all.moved = append(all.moved, f.moved...)
		all.removed = append(all.removed, f.removed...)
		all.references = append(all.references, f.references...)
		all.providers = append(all.providers, f.providers...)
		all.modules += f.modules
		all.unknown += f.unknown
	})
	return all, err
}

func argumentNames(r *resourceBlock) (names []string) {
	for _, v := range r.args {
		names = append(names, v.name)
	}
	return names
}

func summary(r *resourceBlock) string {
	args, open := argumentNames(r), slices.Clone(r.open)
	slices.Sort(open)
	return fmt.Sprintf("%s.%s %v open%v ignored%v%v keys%v", r.typ, r.name, args, open, r.ignored, r.ignoreAll, r.keys)
}

const sample = `terraform {
  required_providers {
    heroku = {
      source  = "heroku/heroku"
      version = "~> 5.4.2"
    }
    old = "1.0"
  }
}

provider "aws" { region = "us-east-1" }

resource "aws_iam_policy" "a" {
  name   = "one"
  policy = <<POLICY
{
  "Statement": [{"Resource": "$${aws:username}"}]
}
POLICY
  path = "/"
}
/* resource "aws_vpc" "commented" {
}
*/
resource "heroku_app" "b" {
  config_vars = {
    ONE   = "a"
    "TWO" = "b", THREE = <<-EOT
      }
      ${aws_iam_policy.a.name}
    EOT
  }
  region = "us" # comment
  // region = "eu"
  space  = null
  stack  = "${aws_iam_policy.a.arn}"
  buildpacks = [
    "x", # }
    data.aws_region.r.name,
  ]
  acm = !true
  organization { name = "o" }
}

resource "aws_instance" "c" {
  ami           = var.ami
  user_data     = "${local.data}"
  instance_type = var.big ? "a" : null
  subnet_id     = aws_subnet.s["x"].id
  tags          = merge({ a = 1 }, var.tags)
  count         = 2
  dynamic "ebs_block_device" {
    for_each = var.disks
    content { size = ebs_block_device.value }
  }
  lifecycle { ignore_changes = [ami, tags["x"]] }
}

resource "aws_vpc" "d" {
  lifecycle {
    ignore_changes = all
  }
}

moved {
  from = aws_vpc.old
  to   = aws_vpc.d
}

removed {
  from = aws_vpc.gone
  lifecycle { destroy = false }
}

module "m" {
  source = "./m"
}
`

func TestReadConfig(t *testing.T) {
	for _, text := range []string{sample, strings.ReplaceAll(sample, "\n", "\r\n"), strings.TrimSuffix(sample, "\n")} {
		f, err := collect(t, text, false)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for i := range f.resources {
			got = append(got, summary(&f.resources[i]))
		}
		want := []string{
			"aws_iam_policy.a [name path policy] open[] ignored[]false keysmap[]",
			"heroku_app.b [acm buildpacks config_vars organization region stack] open[] ignored[]false keysmap[config_vars:[ONE TWO THREE]]",
			"aws_instance.c [subnet_id] open[ami count ebs_block_device instance_type tags user_data] ignored[ami]false keysmap[]",
			"aws_vpc.d [] open[] ignored[]true keysmap[]",
		}
		if !slices.Equal(got, want) {
			t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if fmt.Sprint(f.moved, f.removed, f.providers, f.modules, f.unknown) != "[[aws_vpc.old aws_vpc.d]] [{aws_vpc.gone true}] [{heroku heroku/heroku ~> 5.4.2} {old old 1.0}] 1 0" {
			t.Error(f.moved, f.removed, f.providers, f.modules, f.unknown)
		}
		if n := len(slices.DeleteFunc(f.references, func(s string) bool { return s != "aws_iam_policy.a" })); n != 2 {
			t.Errorf("%d references", n)
		}
	}
}

// A map of which only a part is literal must not look complete.
func TestUndecidedMaps(t *testing.T) {
	for value, known := range map[string]bool{
		`{}`: true, `{ A = 1 }`: true, `{ "a\u0062" = 1 }`: true, `{ "A" : 1, B = { C = 2 } }`: true, `{ A = [1, 2], B = f("x", "y") }`: true,
		`{ (var.k) = 1 }`: false, `{ "${var.k}" = 1 }`: false, `{ for k in var.l : k => 1 }`: false, `merge({ A = 1 }, {})`: false,
		`var.m`: false, `{ "$${b}" = 1 }`: false, `true ? { A = 1 } : {}`: false,
	} {
		f, err := collect(t, "resource \"heroku_app\" \"a\" {\n config_vars = "+value+"\n}\n", false)
		if err != nil || len(f.resources) != 1 {
			t.Fatalf("%s: %v", value, err)
		}
		r := &f.resources[0]
		if (len(r.args) == 1) != known || (len(r.open) == 0) != known {
			t.Errorf("%s: %s", value, summary(r))
		}
	}
}

// parsed lists what the HCL parser finds.
func parsed(data []byte) (list []string, ok bool) {
	file, diags := hclsyntax.ParseConfig(data, "", hcl.InitialPos)
	if diags.HasErrors() {
		return nil, false
	}
	body := file.Body.(*hclsyntax.Body)
	for _, b := range body.Blocks {
		if b.Type != "resource" || len(b.Labels) != 2 {
			continue
		}
		names := []string{}
		for name := range b.Body.Attributes {
			names = append(names, name)
		}
		for _, inner := range b.Body.Blocks {
			if inner.Type == "dynamic" && len(inner.Labels) == 1 {
				names = append(names, inner.Labels[0])
			} else {
				names = append(names, inner.Type)
			}
		}
		slices.Sort(names)
		list = append(list, b.Labels[0]+"."+b.Labels[1]+fmt.Sprint(slices.Compact(names)))
	}
	return list, len(body.Attributes) == 0
}

// Whatever happens to a file, the reader must find every resource and argument
// that the HCL parser finds, or refuse the file.
func TestReaderAgreesWithParser(t *testing.T) {
	check := func(text string) {
		t.Helper()
		want, valid := parsed([]byte(text))
		if !valid {
			return
		}
		f, err := collect(t, text, false)
		if err != nil {
			return
		}
		if len(f.resources) != len(want) {
			t.Fatalf("%d resources instead of %d in\n%s", len(f.resources), len(want), text)
		}
		for i, r := range f.resources {
			args := argumentNames(&r)
			for _, name := range slices.Concat(args, r.open) {
				if !strings.Contains(want[i], name) {
					t.Fatalf("%s is not in %s of\n%s", name, want[i], text)
				}
			}
			_, list, _ := strings.Cut(strings.TrimSuffix(want[i], "]"), "[")
			for _, name := range strings.Fields(list) {
				if !slices.Contains(args, name) && !slices.Contains(r.open, name) && !metaArgument(name) &&
					!strings.Contains(text, "null") {
					t.Fatalf("%s is missing in %s of\n%s", name, summary(&r), text)
				}
			}
		}
	}
	accepted := 0
	for i := range len(sample) {
		check(sample[:i])
		check(sample[:i] + sample[i+1:])
		for _, extra := range []string{"\n", "}", "{", "\"", "=", " x ", "/*", "#", "<<E\n"} {
			check(sample[:i] + extra + sample[i:])
		}
	}
	// The reader may accept text that the parser refuses only if it is a
	// detail inside of a value.
	for i := range len(sample) {
		for _, text := range []string{sample[:i], sample[:i] + sample[i+1:]} {
			_, valid := parsed([]byte(text))
			if _, err := collect(t, text, false); err == nil && !valid {
				accepted++
				if testing.Verbose() && accepted < 40 {
					t.Logf("accepted: ...%q", text[max(0, i-30):min(len(text), i+20)])
				}
			}
		}
	}
	t.Logf("%d of %d invalid texts accepted", accepted, 2*len(sample))
}

func TestInvalidConfigurationIsRefused(t *testing.T) {
	for _, text := range []string{
		"resource \"a_b\" \"c\" {\n  x = 1\n", "resource \"a_b\" \"c\" {\n  x = \n}\n", "resource \"a_b\" \"c\" {\n  x = 1 2\n}\n",
		"resource \"a_b\" {\n}\n", "x = 1\n", "resource \"a_b\" \"c\" {\n  x = 1\n  x = 2\n}\n", "resource \"a_b\" \"c\" {\n  x = [1, 2}\n}\n",
		"resource \"a_b\" \"c\" {\n  x = \"unfinished\n}\n", "resource \"a_b\" \"c\" {\n  x = <<EOT\n}\n", "}\n", "/* \n}\n", "\x00\n",
		"resource \"${x}\" \"c\" {\n}\n", "resource \"a_b\" \"c\" { x = 1 y = 2 }\n",
	} {
		if f, err := collect(t, text, false); err == nil {
			t.Errorf("accepted %q: %+v", text, f)
		}
	}
	if f, err := collect(t, "future \"x\" {\n}\n", false); err != nil || f.unknown != 1 {
		t.Errorf("unknown block: %+v, %v", f, err)
	}
}

func TestReadJSONConfig(t *testing.T) {
	const text = `{"//":"comment","terraform":{"required_providers":[{"heroku":{"source":"heroku/heroku","version":"~> 5.4.2"}}]},
"resource":{"heroku_app":{"b":{"config_vars":{"ONE":"a"},"space":null,"region":"${var.r}","stack":"${aws_vpc.a.id}","organization":[{"name":"o"}],
"lifecycle":{"ignore_changes":["name"]},"dynamic":{"x":{}}}},"aws_vpc":{"a":{"lifecycle":[],"count":2}}},
"output":{"o":{"value":"x"}}}`
	f, err := collect(t, strings.Replace(text, `"lifecycle":[],`, "", 1), true)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{summary(&f.resources[0]), summary(&f.resources[1])}
	want := []string{"heroku_app.b [config_vars organization stack] open[region x] ignored[name]false keysmap[config_vars:[ONE]]", "aws_vpc.a [] open[count] ignored[]false keysmap[]"}
	if !slices.Equal(got, want) || fmt.Sprint(f.providers, f.references, f.unknown, f.modules) != "[{heroku heroku/heroku ~> 5.4.2}] [aws_vpc.a] 0 0" {
		t.Errorf("got %v %v %v", got, f.providers, f.references)
	}
	for _, text := range []string{
		text, `{"resource":{"a_b":{"c":{}}}`, `{"resource":{"a_b":{"c":[{}]}}}`, `{"resource":{"a_b":{"c":{},"c":{}}}}`, `{} {}`, `[]`, ``,
		`{"resource":{"a_b":{"c":null}}}`,
	} {
		if f, err := collect(t, text, true); err == nil {
			t.Errorf("accepted %s: %+v", text, f)
		}
	}
	if f, err := collect(t, `{"moved":[{"from":"a_b.c","to":"a_b.d"}],"module":{"m":{"source":"./m"}}}`, true); err != nil || f.unknown != 1 || f.modules != 1 {
		t.Errorf("%+v, %v", f, err)
	}
}

// Long generated files are read block by block, also with a brace of a
// heredoc at the start of a line.
func TestReadConfigInParts(t *testing.T) {
	var text strings.Builder
	const n = 500
	for i := range n {
		fmt.Fprintf(&text, "resource \"aws_iam_policy\" \"p%d\" {\n  policy = <<P\n{\n  \"a\": 1\n}\nP\n\n  name = %q\n}\n\n", i, strings.Repeat("x", i))
	}
	parts := 0
	total := 0
	if err := readConfig(strings.NewReader(text.String()), func(f *fragment) {
		parts++
		for _, r := range f.resources {
			if r.name != fmt.Sprintf("p%d", total) || !slices.Equal(argumentNames(&r), []string{"name", "policy"}) {
				t.Fatalf("resource %d: %+v", total, r)
			}
			total++
		}
	}); err != nil || total != n || parts < n/20 {
		t.Errorf("%d resources in %d parts, %v", total, parts, err)
	}
}
