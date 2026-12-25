// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// Isolate the capability matrix in this package's test binary; collectors
// can be developed independently and do not need an SDK or plugin here.
func init() {
	inventory.Register("aws_example2", inventory.Capability{Service: "example", StateID: regexp.MustCompile(`^ex-[0-9]+$`), ImportByID: true})
	inventory.Register("aws_example_observation", inventory.Capability{Service: "example"})
}

func TestCatalogMatchingRequiresBindingAndExactID(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	file := func(name, text string) string {
		t.Helper()
		if err := root.WriteFile(name, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, name)
	}
	inv := file("inventory.json", `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[
		{"type":"aws_example2","status":"complete","resources":[{"id":"ex-1","ownership":"account"},{"id":"ex-2","name":"ex-1","ownership":"account"}]},
		{"type":"aws_example_observation","status":"complete","resources":[{"id":"ex-3","ownership":"account"}]}
	]}`)
	const state = `{"version":4,"resources":[
		{"mode":"managed","type":"aws_example2","name":"resource","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"ex-1","name":"ex-2","arn":"arn:aws:example:us-east-1:123456789012:object/ex-1"}}]},
		{"mode":"managed","type":"aws_example_observation","name":"other","instances":[{"attributes":{"id":"ex-3"}}]}
	]}`
	states := []string{file("state.json", state)}
	bind := []string{"1:aws:123456789012:us-east-1"}
	if _, err := Compare(inv, states, nil, nil, ""); err == nil {
		t.Fatal("accepted catalog ARN without a reviewed binding")
	}
	r, err := Compare(inv, states, bind, []string{"1:aws_example2.new=ex-1", "1:aws_example2.other=ex-2"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Unsupported != 2 || len(r.Findings) != 3 || r.Findings[0].Status != "managed" || r.Findings[1].Status != "unmanaged" || r.Findings[2].Status != "unsupported" {
		t.Fatalf("wrong ownership: %+v", r)
	}
	for _, f := range r.Findings[:2] {
		if f.Withheld != "state_matching_only" || f.Block != "" {
			t.Fatalf("unreviewed proposal: %+v", f)
		}
	}
	for _, bad := range []string{strings.Replace(state, `"id":"ex-1"`, `"id":"invalid"`, 1), strings.Replace(state, "us-east-1", "us-west-2", 1)} {
		if _, err := Compare(inv, []string{file("bad.json", bad)}, bind, nil, ""); err == nil {
			t.Fatal("binding overrode invalid evidence")
		}
	}
}
