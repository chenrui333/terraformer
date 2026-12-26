// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"
)

// Sharing equal settings must never give a resource those of another one.
func TestReadSharesEqualConfigs(t *testing.T) {
	var rows []string
	for i := range 3 * maxConfigs {
		config := `{"cidr":"10.0.0.0/16","tenancy":"default"}`
		switch i % 8 {
		case 1:
			config = `{"tenancy":"default","cidr":"10.0.0.0/16"}`
		case 2:
			config = fmt.Sprintf(`{"cidr":"%d"}`, i)
		case 3:
			config = `{"cidr":null}`
		case 4:
			config = `{}`
		case 5: // The same text on another side of the quotes.
			config = `{"a":"b\"\"c\"\"d"}`
		case 6:
			config = `{"a":"b","c":"d"}`
		}
		field := `,"config":` + config
		if i%8 == 7 {
			field = ""
		}
		links := strings.TrimSuffix(strings.Repeat(`{"type":"aws_vpc","id":"vpc-1","relation":"peer"},`, i%8), ",")
		rows = append(rows, fmt.Sprintf(`{"id":"vpc-%08d","ownership":"account","links":[%s]%s}`, i, links, field))
	}
	input := `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[{"type":"aws_vpc","status":"complete","resources":[` + strings.Join(rows, ",") + `]}]}`
	got, err := Read(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	var want Snapshot
	if err := json.Unmarshal([]byte(input), &want); err != nil {
		t.Fatal(err)
	}
	if err := want.Normalize(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Error("sharing changed the snapshot")
	}
	a, b := got.Collections[0].Resources[0].Config, got.Collections[0].Resources[1].Config
	if reflect.ValueOf(a).Pointer() != reflect.ValueOf(b).Pointer() || !maps.Equal(a, b) {
		t.Error("equal settings are not shared")
	}
	for _, config := range []string{`null`, `{"a":1}`, `{"a":"b","a":"b"}`} {
		if _, err := Read(strings.NewReader(strings.Replace(input, `{}`, config, 1))); err == nil {
			t.Errorf("accepted config %s", config)
		}
	}
}
