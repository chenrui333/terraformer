// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// privateReview sets every field that a private review can have on one side
// or the other, except claims_omitted, which excludes claims.
func privateReview(t *testing.T) Report {
	t.Helper()
	const kind = "aws_vpc"
	check := func(err error) {
		if err != nil {
			t.Helper()
			t.Fatal(err)
		}
	}
	snapshot := func(account, cidr string) inventory.Snapshot {
		stamp := time.Date(2027, 1, 1, 0, 0, 0, 123, time.UTC)
		row := func(id string, links ...inventory.Link) inventory.Resource {
			return inventory.Resource{ID: id, Ownership: "account", Links: links, Config: map[string]string{"cidr": cidr, "tenancy": "default", "secondary_cidrs": inventory.NotSet}}
		}
		link := func(id string) inventory.Link { return inventory.Link{Type: kind, ID: id, Relation: "peer"} }
		foreign := inventory.Link{Type: kind, ID: "vpc-66666666", Relation: "peer", Account: "333333333333", Inferred: true}
		s := inventory.Snapshot{Version: 2, Provider: "aws", Account: account, Region: "us-east-1",
			Provenance: &inventory.Provenance{Partition: "aws", EndpointRegion: "us-east-1", StartedAt: stamp, CompletedAt: stamp, TerraformerVersion: "v0", SelectedTypes: []string{kind}, ReadPermissions: map[string]string{kind: "ec2:DescribeVpcs"}},
			Collections: []inventory.Collection{{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{
				row("vpc-11111111"), row("vpc-22222222", link("vpc-11111111"), link("vpc-33333333")), row("vpc-44444444", link("vpc-55555555")), row("vpc-55555555", link("vpc-44444444"), foreign)}}}}
		check(s.Normalize())
		return s
	}
	a, b := snapshot("111111111111", "10.0.0.0/16"), snapshot("222222222222", "10.1.0.0/16")
	diff, err := comparison.CompareMigration(a, b, strings.NewReader(`{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"222222222222","region":"us-east-1"},"pairs":[{"logical_id":"n","type":"aws_vpc","left":"vpc-11111111","right":"vpc-11111111"}]}`))
	check(err)
	owner := func(state int) adoption.Owner { return adoption.Owner{State: state, Address: "aws_vpc.a"} }
	owners := &adoption.Report{LineageIDs: []string{"one", ""}, Unsupported: 1, Findings: []adoption.Finding{
		{Type: kind, Item: 1, Status: "duplicate_owners", Coverage: inventory.Complete, Owners: []adoption.Owner{owner(1), owner(2)}},
		{Type: kind, Item: 2, Status: "managed", Coverage: inventory.Complete, Owners: []adoption.Owner{owner(1)}},
		{Type: kind, Status: "absent", Coverage: inventory.Complete, Owners: []adoption.Owner{owner(1)}}}}
	graph := func(s inventory.Snapshot) relationships.Report {
		g, err := relationships.BuildMigration([]inventory.Snapshot{s})
		check(err)
		return g
	}
	left, right := graph(a), graph(b)
	r, err := Bilateral(a, b, left, right, owners, owners, diff, left.Nodes.Key(0), true)
	check(err)
	rule := `{"side":"source","partition":"aws","key":"` + left.Nodes.Key(0) + `","classification":"retained","owner":"o","reason":"r"}`
	check(r.ApplyPolicy(strings.NewReader(`{"version":1,"declarations":[`+rule+`]}`), time.Now(), a, b, left, right, true))
	r.Destination.Nodes[0].OtherStates = []int{1}
	r.Observation.Unresolved = 1
	return r
}

// everyValue visits each addressable value below v, depth first.
func everyValue(path string, v reflect.Value, visit func(string, reflect.Value)) {
	visit(path, v)
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			everyValue(path, v.Elem(), visit)
		}
	case reflect.Slice:
		for i := range v.Len() {
			everyValue(path+"[]", v.Index(i), visit)
		}
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			return
		}
		for i := range v.NumField() {
			everyValue(path+"."+v.Type().Field(i).Name, v.Field(i), visit)
		}
	}
}

// variants lists replacements that a check might treat differently in memory
// and in an encoded report.
func variants(v reflect.Value) []any {
	switch v.Kind() {
	case reflect.String:
		return []any{"", "canary", v.String() + "\xff", v.String() + "<\u2028"}
	case reflect.Bool:
		return []any{!v.Bool()}
	case reflect.Int:
		return []any{-1, 0, 1, 2, 4, 99, maxClaims + 1}
	case reflect.Pointer:
		return []any{reflect.Zero(v.Type()).Interface()}
	case reflect.Slice:
		list := []any{reflect.Zero(v.Type()).Interface(), reflect.MakeSlice(v.Type(), 0, 0).Interface()}
		if n := v.Len(); n > 0 {
			list = append(list, v.Slice(0, n-1).Interface(), reflect.AppendSlice(v.Slice3(0, n, n), v.Slice(0, 1)).Interface())
		}
		return list
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			return []any{time.Time{}, time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2028, 1, 1, 0, 0, 0, 1, time.FixedZone("", 5400))}
		}
	}
	return nil
}

// A report accepted in memory must be exactly one that a later run accepts
// from the file, with the same outcome and the same error otherwise.
func TestIndexWritable(t *testing.T) {
	base, err := IndexWritable(privateReview(t))
	if err != nil {
		t.Fatal(err)
	}
	compare := func(name string, r Report) (accepted bool) {
		var file bytes.Buffer
		var want PrivateReview
		wantErr := r.Render(&file, "json")
		if wantErr == nil {
			want, wantErr = ReadPrevious(bytes.NewReader(file.Bytes()))
		} else {
			wantErr = errUnwritable
		}
		got, err := IndexWritable(r)
		if bytes.Contains(file.Bytes(), []byte("\ufffd")) {
			wantErr = errUnwritable // The file would name another object.
		}
		if err != nil || wantErr != nil {
			if err == nil || wantErr == nil || err.Error() != wantErr.Error() {
				t.Errorf("%s: %v in memory, %v from the file", name, err, wantErr)
			}
			return false
		}
		var again [2]bytes.Buffer
		for i, review := range []PrivateReview{want, got} {
			if err := review.Report.Render(&again[i], "json"); err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.Equal(again[0].Bytes(), again[1].Bytes()) {
			t.Errorf("%s: the file describes another report", name)
		}
		for i := range 2 {
			x, xErr := []PrivateReview{base, want}[i].Compare([]PrivateReview{want, base}[i], (&[]PrivateReview{want, base}[i].Report).Settled(Lost{}, false))
			y, yErr := []PrivateReview{base, got}[i].Compare([]PrivateReview{got, base}[i], (&[]PrivateReview{got, base}[i].Report).Settled(Lost{}, false))
			if !reflect.DeepEqual(x, y) || (xErr == nil) != (yErr == nil) {
				t.Errorf("%s: comparisons differ", name)
			}
		}
		return true
	}
	if !compare("unchanged", privateReview(t)) {
		t.Fatal("rejected a valid review")
	}
	unset := make(map[string]bool)
	count, accepted := 0, 0
	// Checks sort findings in place, so that every change needs a new review.
	for {
		var name string
		r, position := privateReview(t), 0
		everyValue("", reflect.ValueOf(&r).Elem(), func(path string, v reflect.Value) {
			path = strings.TrimPrefix(path, ".Destination")
			if count == 0 {
				if empty, ok := unset[path]; !ok || empty {
					unset[path] = v.IsZero()
				}
			}
			list := variants(v)
			if n := count - position; name == "" && n >= 0 && n < len(list) {
				name = fmt.Sprintf("%s variant %d", path, n)
				v.Set(reflect.ValueOf(list[n]).Convert(v.Type()))
			}
			position += len(list)
		})
		if name == "" {
			break
		}
		count++
		if compare(name, r) {
			accepted++
		}
	}
	delete(unset, ".Observation.ClaimsOmitted") // Excludes claims.
	delete(unset, ".Destination")               // Has no third level.
	for path, empty := range unset {
		if empty {
			t.Errorf("the review leaves %s unset", path)
		}
	}
	if accepted < 100 || count-accepted < 100 {
		t.Errorf("%d of %d changes accepted", accepted, count)
	}
}
