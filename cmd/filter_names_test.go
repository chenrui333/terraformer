// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// Generators see only the parsed filters. If the short and the full name of a
// type give the same ones, discovery sends the same requests for both.
func TestShortAndFullTypeNamesAreTheSameFilter(t *testing.T) {
	raw, err := os.ReadFile("../tests/providers/matrix.json")
	if err != nil {
		t.Fatal(err)
	}
	var matrix map[string]map[string]struct {
		Types map[string]json.RawMessage `json:"types"`
	}
	if err := json.Unmarshal(raw, &matrix); err != nil {
		t.Fatal(err)
	}
	const acl = "User:a|*|Write|Allow|Topic|b|Literal"
	for name, create := range providerGenerators() {
		t.Run(name, func(t *testing.T) {
			var kinds []string
			for kind := range matrix[name]["primary"].Types {
				kinds = append(kinds, kind)
			}
			if len(kinds) == 0 {
				t.Fatal("the matrix has no types")
			}
			parse := func(g terraformutils.ServiceGenerator, filter string) ([]terraformutils.ResourceFilter, bool) {
				err := g.ParseFilters([]string{filter})
				return g.GetFilters(), err == nil
			}
			for service, g := range create().GetSupportedService() {
				terraformutils.ConfigureService(g, service, false, name)
				for _, kind := range kinds {
					_, short, _ := strings.Cut(kind, "_")
					for _, form := range [][2]string{{"", "=a:'b:c'"}, {"", "=" + acl}, {"Type=", ";Name=id;Value=" + acl}, {"Type=", ";Name=name;Value=a"}} {
						want, ok := parse(g, form[0]+short+form[1])
						got, full := parse(g, form[0]+kind+form[1])
						if ok != full || ok && !reflect.DeepEqual(got, want) {
							t.Fatalf("%s: %s%s%s gives %v (%t), with the short name %v (%t)", service, form[0], kind, form[1], got, full, want, ok)
						}
					}
				}
			}
		})
	}
}
