// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestGraphJSONParity(t *testing.T) {
	const special = "\"\\\n\x00<>&\u2028\u2029\xff"
	for _, r := range []Report{
		{},
		{Coverage: map[string]string{}, Nodes: []Node{}, Edges: []Reference{}, MigrationOrder: []Group{}, Path: []string{}},
		{
			Version:        1,
			Coverage:       map[string]string{"z": special, "a": "complete", special: "denied"},
			Nodes:          []Node{{Key: special, Ownership: "account", Dependents: 3}, {Unresolved: true}},
			Edges:          []Reference{{From: special, To: "to", Relation: special, Inferred: true, CrossAccount: true}},
			MigrationOrder: []Group{{Members: []string{special, "to"}, Cycle: true}, {}, {Members: []string{}}},
			Path:           []string{special, strings.Repeat("x", 100000)},
		},
	} {
		var got, want bytes.Buffer
		if err := json.NewEncoder(&want).Encode(r); err != nil {
			t.Fatal(err)
		}
		if err := r.JSON(&got); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Bytes(), want.Bytes()) {
			t.Fatalf("graph JSON differs: got %.300q, want %.300q", got.String(), want.String())
		}
	}
}

type interruptedGraph struct {
	writes int
	err    error
}

func (w *interruptedGraph) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == 1 {
		return len(p), nil
	}
	return len(p) / 2, w.err
}

func TestGraphJSONInterrupted(t *testing.T) {
	r := Report{Nodes: make([]Node, 10000)}
	for _, cause := range []error{nil, io.ErrClosedPipe} {
		w := &interruptedGraph{err: cause}
		want := cause
		if want == nil {
			want = io.ErrShortWrite
		}
		if err := r.JSON(w); !errors.Is(err, want) || w.writes != 2 {
			t.Fatalf("got %v after %d writes, want %v on second write", err, w.writes, want)
		}
	}
}
