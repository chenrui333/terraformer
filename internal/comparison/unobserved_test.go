// SPDX-License-Identifier: Apache-2.0

package comparison

import (
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// Labels describe a pair to the reader. They must not identify the evidence.
func TestUnobservedIgnoresLabels(t *testing.T) {
	const kind = "aws_vpc"
	side := func(account string, omitted ...string) inventory.Snapshot {
		s := inventory.Snapshot{Version: 1, Provider: "aws", Account: account, Region: "us-east-1", Collections: []inventory.Collection{{Type: kind, Status: inventory.Complete}}}
		for _, id := range []string{"vpc-11111111", "vpc-22222222"} {
			r := inventory.Resource{ID: id, Ownership: "account", Config: map[string]string{"cidr": "10.0.0.0/16", "tenancy": "default", "secondary_cidrs": "100.64.0.0/16"}}
			for _, field := range omitted {
				delete(r.Config, field)
			}
			s.Collections[0].Resources = append(s.Collections[0].Resources, r)
		}
		return s
	}
	digest := func(first, second, a, b string, omitted ...string) string {
		t.Helper()
		rules := `{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"222222222222","region":"us-east-1"},"pairs":[
{"logical_id":"` + first + `","type":"aws_vpc","left":"vpc-11111111","right":"` + a + `"},
{"logical_id":"` + second + `","type":"aws_vpc","left":"vpc-22222222","right":"` + b + `"}]}`
		r, err := CompareMigration(side("111111111111", omitted...), side("222222222222", omitted...), strings.NewReader(rules))
		if err != nil {
			t.Fatal(err)
		}
		return r.Migration[0].Unobserved()
	}
	const one, two = "vpc-11111111", "vpc-22222222"
	want := digest("a", "b", one, two, "tenancy")
	if want == "" || digest("z", "b", one, two, "tenancy") != want {
		t.Error("renaming a pair changed its evidence")
	}
	if digest("a", "b", two, one, "tenancy") == want || digest("a", "b", one, two, "cidr") == want || digest("a", "b", one, two, "cidr", "tenancy") == want {
		t.Error("different evidence looks the same")
	}
	if digest("a", "b", one, two) != "" {
		t.Error("complete evidence has a gap")
	}
}
