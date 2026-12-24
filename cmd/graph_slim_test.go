//go:build tfm_select && !tfm_kubernetes

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The operations-profile gate runs TestLocalOnly* against the actual infra
// and infra-core tags. Neither build includes the Kubernetes graph adapter.
func TestLocalOnlyGraphWithoutKubernetes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inventory.json")
	const input = `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":"aws_subnet","status":"complete","resources":[{"id":"subnet-12345678","ownership":"account","dependencies":["vpc-12345678"]}]}]}`
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(flags ...string) (string, error) {
		root := NewCmdRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(append([]string{"graph", "--inventory", path}, flags...))
		err := root.Execute()
		return out.String(), err
	}
	out, err := run("--format", "dot")
	if err != nil || !strings.Contains(out, `"aws/123456789012/us-east-1/aws_subnet/subnet-12345678" -> "aws/123456789012/us-east-1/aws_vpc/vpc-12345678"`) {
		t.Fatalf("offline graph: %v, output: %s", err, out)
	}
	out, err = run("--kubernetes-file", "list.json", "--cluster-arn", "arn:aws:eks:us-east-1:123456789012:cluster/example")
	if err == nil || !strings.Contains(err.Error(), "lacks Kubernetes inventory support") || out != "" {
		t.Fatalf("unsupported cluster input: %v, output: %s", err, out)
	}
}
