// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

func TestReadMemory(t *testing.T) {
	const count, degree = 20000, 5
	link := `{"type":"aws_vpc","id":"vpc-1","relation":"peer"}`
	rows := make([]string, count)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"id":"vpc-%08d","ownership":"account","links":[%s]}`, i, strings.Repeat(link+",", degree-1)+link)
	}
	input := `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[{"type":"aws_vpc","status":"complete","resources":[` + strings.Join(rows, ",") + `]}]}`
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	s, err := Read(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	kept := uint64(unsafe.Sizeof(Resource{}) + degree*unsafe.Sizeof(Link{}))
	// Besides what it returns, Read needs a copy of each resource and its text.
	// It takes 2.3 times as much, or 2.5 times in a race build. Lists that grow
	// by copying take five times as much.
	if used := (after.TotalAlloc - before.TotalAlloc) / count; used > 3*kept {
		t.Errorf("read %d bytes for each resource of %d bytes", used, kept)
	} else {
		t.Logf("read %d bytes for each resource of %d bytes", used, kept)
	}
	runtime.KeepAlive(s)
	for _, bad := range []string{`{}`, `5`, `"x"`, `[null]`, `[[]]`, `[5]`, `[{},]`, `[{"id":"a"}`, `null`} {
		for _, field := range []string{`"links":[` + strings.Repeat(link+",", degree-1) + link + `]`, `"resources":[` + rows[0] + `,` + rows[1]} {
			name, _, _ := strings.Cut(field, ":")
			if _, err := Read(strings.NewReader(strings.Replace(input, field, name+":"+bad, 1))); err == nil {
				t.Errorf("accepted %s:%s", name, bad)
			}
		}
	}
}
