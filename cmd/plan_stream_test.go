// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/chenrui333/terraformer/version"
)

func TestReplayInventoryTruncated(t *testing.T) {
	data := `{"Version":"` + version.Version + `","Provider":"aws","ImportedResource":{"svc":[{},` +
		`{"Item":{"nested":[1.23e-42,"\u263a"]}}],"empty":[]}}`
	for cut := range len(data) {
		if plan, err := decodePlan(strings.NewReader(data[:cut])); err == nil || plan != nil {
			t.Fatalf("returned a partial plan or no error at byte %d", cut)
		}
	}
	plan, err := decodePlan(iotest.OneByteReader(strings.NewReader(data)))
	if err != nil {
		t.Fatal(err)
	}
	want := []any{json.Number("1.23e-42"), "\u263a"}
	if got := plan.ImportedResource["svc"][1].Item["nested"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("nested values across read boundaries: got %#v, want %#v", got, want)
	}
}

func TestReplayInventoryLargeRows(t *testing.T) {
	const count = 4096
	payload := strings.Repeat("x", 1<<20)
	input := io.MultiReader(
		strings.NewReader(`{"ImportedResource":{"svc":[{"Item":{"payload":"`),
		strings.NewReader(payload),
		strings.NewReader(`"}},`+strings.Repeat(`{"Item":{"number":9007199254740993}},`, count)+
			`{"AdditionalFields":{"number":-0.0012300E+400}}]},"Provider":"aws","Version":"`+version.Version+`"}`),
	)
	plan, err := decodePlan(input)
	if err != nil {
		t.Fatal(err)
	}
	rows := plan.ImportedResource["svc"]
	if len(rows) != count+2 || rows[0].Item["payload"] != payload ||
		rows[count+1].AdditionalFields["number"] != json.Number("-0.0012300E+400") {
		t.Fatal("large inventory lost its first or last row")
	}
	for i, row := range rows[1 : count+1] {
		if row.Item["number"] != json.Number("9007199254740993") {
			t.Fatalf("lost integer precision at row %d", i+1)
		}
	}
}

// The input size only guides allocation. A wrong guess must not lose, repeat
// or reorder rows.
func TestReplayInventorySizes(t *testing.T) {
	for _, counts := range [][]int{{rowsPerPiece - 1}, {rowsPerPiece}, {rowsPerPiece + 1}, {5 * rowsPerPiece}, {10, 4 * rowsPerPiece, 3}, {3 * rowsPerPiece, rowsPerPiece, 2*rowsPerPiece + 7}} {
		var services, names []string
		for i, count := range counts {
			rows := make([]string, count)
			for j := range rows {
				// Later rows are shorter or longer than the first ones.
				rows[j] = fmt.Sprintf(`{"ResourceName":"%d","Provider":"%s"}`, j, strings.Repeat("p", 300*(i%2)+j%600))
			}
			names = append(names, fmt.Sprintf(`"s%d"`, i))
			services = append(services, names[i]+":["+strings.Join(rows, ",")+"]")
		}
		data := `{"Version":"` + version.Version + `","Options":{"Resources":[` + strings.Join(names, ",") + `]},"ImportedResource":{` + strings.Join(services, ",") + `}}`
		for _, input := range []io.Reader{strings.NewReader(data), io.MultiReader(strings.NewReader(data))} {
			plan, err := decodePlan(input)
			if err != nil {
				t.Fatal(err)
			}
			for i, count := range counts {
				rows := plan.ImportedResource[fmt.Sprintf("s%d", i)]
				if len(rows) != count {
					t.Fatalf("got %d rows of %v", len(rows), counts)
				}
				for j := range rows {
					if rows[j].ResourceName != fmt.Sprint(j) || len(rows[j].Provider) != 300*(i%2)+j%600 {
						t.Fatalf("wrong row %d: %+v", j, rows[j])
					}
				}
			}
		}
	}
}

func FuzzSavedPlanStreamEquivalence(f *testing.F) {
	for _, fields := range []string{
		`"ImportedResource":{"a":[{"Item":{"a":1}}],"a":[{}],"A":null},"importedresource":{"b":[]}`,
		`"ImportedResource":{"a":[]},"ImportedResource":null,"ImportedResource":{"b":[null]}`,
		`"ImportedResource":{"svc":[{"Item":{"n":42,"n":1e999},"Item":{"other":-0}}]}`,
		`"Options":{"Verbose":true},"options":{"Output":"hcl"},"Args":[null],"args":["valid"]`,
		`"Args":["valid"],"args":[null]`,
		`"ImportedResource":{"svc":[{"Unknown":true}]},"ImportedResource":null`,
		`"ImportedResource":{"svc":[{},]}`,
		`"ImportedResource":{"svc":[{}]`,
		`"ImportedResource":{"svc":[]}} {`,
	} {
		f.Add(fields)
	}
	f.Fuzz(func(t *testing.T, fields string) {
		data := `{"Version":"` + version.Version + `","Provider":"aws",` + fields + `}`
		got, err := decodePlan(strings.NewReader(data))
		want := bufferedReplayPlan(data)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("streamed and buffered plans differ (stream error: %v, buffered accepted: %t)", err, want != nil)
		}
	})
}

// Keep the original single-value decoder as an independent wire-format oracle.
// A defined type bypasses ImportPlan.UnmarshalJSON, which uses the streaming path.
func bufferedReplayPlan(data string) *ImportPlan {
	type record ImportPlan
	plan := &ImportPlan{decoded: true}
	wire := struct {
		*record
		Args []*string
	}{record: (*record)(plan)}
	dec := json.NewDecoder(strings.NewReader(data))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if dec.Decode(&wire) != nil {
		return nil
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil
	}
	if wire.Args != nil {
		plan.Args = make([]string, len(wire.Args))
		for i, arg := range wire.Args {
			if arg == nil {
				return nil
			}
			plan.Args[i] = *arg
		}
	}
	if plan.checkCompatibility() != nil {
		return nil
	}
	return plan
}
