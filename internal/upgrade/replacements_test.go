// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

func TestMinorVersion(t *testing.T) {
	for constraint, want := range map[string]string{
		"~> 6.75.0": "6.75", "6.75.2": "6.75", "= 6.75.0": "6.75", "~>6.75.0": "6.75",
		"": "", "~> 6.75": "", ">= 6.75.0": "", "~> 6.75.0, != 6.75.1": "", "6.75.0-beta1": "", "secret": "",
	} {
		if got := minorVersion(constraint); got != want {
			t.Errorf("%q: %q", constraint, got)
		}
	}
}

// Only what a plugin said about the same minor version makes a change a replacement.
func TestForcedReplacement(t *testing.T) {
	known := forced
	t.Cleanup(func() { forced = known })
	forced = func(typ, path, minor string, removed bool) bool {
		list := []string{"ami", "root_block_device.encrypted"}
		if removed {
			list = []string{"key_name", "root_block_device.kms_key_id"}
		}
		return typ == "aws_instance" && minor == "6.75" && slices.Contains(list, path)
	}
	folder := func(version, arguments string) string {
		dir := t.TempDir()
		config := fmt.Sprintf("terraform {\n required_providers {\n  aws = {\n   source = \"hashicorp/aws\"\n   version = %q\n  }\n }\n}\nresource \"aws_instance\" \"a\" {\n%s\n}\n", version, arguments)
		putFile(t, filepath.Join(dir, "main.tf"), []byte(config))
		putFile(t, filepath.Join(dir, "terraform.tfstate"), []byte(`{"version":4,"resources":[{"mode":"managed","type":"aws_instance","name":"a","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"i-0123456789abcdef0"}}]}]}`))
		return dir
	}
	const before = "ami = \"a\"\nhost_id = \"a\"\nkey_name = \"a\"\nroot_block_device {\n encrypted = true\n kms_key_id = \"a\"\n iops = 1\n}"
	const after = "ami = \"b\"\nhost_id = \"b\"\nroot_block_device {\n encrypted = false\n}"
	list := func(version, old, next string) (rows []string) {
		r, err := Run(t.Context(), Input{Old: []string{folder("~> 6.1.0", old)}, New: []string{folder(version, next)}})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range r.Inferred.Findings {
			path := f.Path
			if path == "" {
				path = f.Argument
			}
			rows = append(rows, fmt.Sprint(f.Code, " ", f.Effect, " ", path, " ", f.Rule))
		}
		slices.Sort(rows)
		return rows
	}
	want := []string{
		"argument-removed replace key_name forces-replacement", "argument-removed replace root_block_device.kms_key_id forces-replacement", "argument-removed unknown root_block_device.iops ",
		"changed-value replace ami forces-replacement", "changed-value replace root_block_device.encrypted forces-replacement", "changed-value unknown host_id ",
	}
	if got := list("~> 6.75.0", before, after); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	// Another version, or a constraint that allows several, proves nothing.
	for _, version := range []string{"~> 6.76.0", ">= 6.75.0", "~> 6.0"} {
		if got := list(version, "ami = \"a\"", "ami = \"b\""); !slices.Equal(got, []string{"changed-value unknown ami "}) {
			t.Errorf("%s: %q", version, got)
		}
	}
	// Another form of the same value is no change.
	if got := list("~> 6.75.0", "ami = \"5\"", "ami = 5"); len(got) != 0 {
		t.Errorf("%q", got)
	}
}
