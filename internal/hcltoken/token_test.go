// SPDX-License-Identifier: Apache-2.0

package hcltoken

import (
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// An update of the module that changes the scanner must also change the copy.
func TestScannerIsACopy(t *testing.T) {
	directory, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/hashicorp/hcl/v2").Output()
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(directory)), "hclsyntax", "scan_tokens.go"))
	if err != nil {
		t.Fatal(err)
	}
	own, err := os.ReadFile("scan_tokens.go")
	if err != nil {
		t.Fatal(err)
	}
	// The first line tells the linters whose code this is.
	want := "// Code generated from scan_tokens.rl of github.com/hashicorp/hcl/v2. DO NOT EDIT.\n\n//go:build !disable_grpc_modules\n\n" + regexp.MustCompile(`(?m)^//line .*\n`).ReplaceAllString(string(original), "")
	for _, change := range [][2]string{
		{"package hclsyntax", "package hcltoken"},
		{"import (\n\t\"bytes\"\n\n\t\"github.com/hashicorp/hcl/v2\"\n)", "import \"bytes\""},
		{"start hcl.Pos", "start position"},
	} {
		want = strings.Replace(want, change[0], change[1], 1)
	}
	if words := func(s string) string { return strings.Join(strings.Fields(s), " ") }; words(string(own)) != words(want) {
		t.Error("scan_tokens.go differs from the module; copy it again with the changes in this test")
	}
}

// Both ways give these tokens. Run this with and without disable_grpc_modules.
func compare(t *testing.T, src string) {
	t.Helper()
	want, diags := hclsyntax.LexConfig([]byte(src), "", hcl.InitialPos)
	got, ok := Lex([]byte(src))
	if ok == diags.HasErrors() || len(got) != len(want) {
		t.Fatalf("%q: %d tokens, valid %v; want %d, %v", src, len(got), ok, len(want), diags)
	}
	for i := range got {
		if rune(got[i].Type) != rune(want[i].Type) || string(got[i].Bytes) != string(want[i].Bytes) {
			t.Fatalf("%q: token %d is %q %q, want %q %q", src, i, rune(got[i].Type), got[i].Bytes, rune(want[i].Type), want[i].Bytes)
		}
	}
	if ValidIdentifier(src) != hclsyntax.ValidIdentifier(src) {
		t.Fatalf("%q: valid identifier %v", src, ValidIdentifier(src))
	}
}

func TestSameTokens(t *testing.T) {
	pieces := []string{"a", "tag-1", "_x", "é", "日本", "0", "12.5e3", " ", "\t", "\n", "\r\n", "\"", "${", "%{", "}", "{", "[", "]", "(", ")", "$${", "%%{", "\\\"", "\\n",
		"<<EOT\n", "<<-EOT\n", "EOT\n", "  EOT\n", "EOT", "#c\n", "//c\n", "/*c*/", "/*", "=", "==", "!=", "<=", ">=", "=>", "&&", "||", "&", "|", "^", "~", "!", "?", ":", "::",
		"...", ".", ",", "*", "**", "/", "-", "+", ";", "'", "`", "\u201c", "\ufeff", "\xff", "\x00", "@", "\u200b", "if", "for"}
	for _, piece := range pieces {
		compare(t, piece)
	}
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Reproducible input.
	for range 40000 {
		var b strings.Builder
		for range 1 + random.IntN(12) {
			b.WriteString(pieces[random.IntN(len(pieces))])
		}
		compare(t, b.String())
	}
}
