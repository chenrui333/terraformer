// SPDX-License-Identifier: Apache-2.0

package relationships

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestGraphJSONParity(t *testing.T) {
	const special = "\"\\\n\x00<>&\u2028\u2029\xff"
	for _, r := range []Report{
		{},
		{Coverage: map[string]string{}, Nodes: NodesOf(), Edges: ReferencesOf(), MigrationOrder: OrderOf(), Path: []string{}},
		{
			Version:        1,
			Coverage:       map[string]string{"z": special, "a": "complete", special: "denied"},
			Nodes:          NodesOf(Node{Key: special, Ownership: "account", Dependents: 3}, Node{Unresolved: true}),
			Edges:          ReferencesOf(Reference{From: special, To: "to", Relation: special, Inferred: true, CrossAccount: true}, Reference{To: special}, Reference{Inferred: true}),
			MigrationOrder: OrderOf(Group{Members: []string{special, "to"}, Cycle: true}, Group{Members: []string{"to"}}, Group{Members: []string{""}, Cycle: true}),
			Path:           []string{special, strings.Repeat("x", 100000)},
		},
	} {
		plain := struct {
			Version        int               `json:"version"`
			Coverage       map[string]string `json:"coverage"`
			Nodes          []Node            `json:"nodes"`
			Edges          []Reference       `json:"edges"`
			MigrationOrder []Group           `json:"migration_order"`
			Path           []string          `json:"path,omitempty"`
		}{r.Version, r.Coverage, nil, nil, nil, r.Path}
		if r.Nodes.rows != nil {
			plain.Nodes = r.Nodes.List()
		}
		if r.Edges.refs != nil {
			plain.Edges = slices.AppendSeq([]Reference{}, r.Edges.All())
		}
		if r.MigrationOrder.members != nil {
			plain.MigrationOrder = slices.AppendSeq([]Group{}, r.MigrationOrder.All())
		}
		var got, want bytes.Buffer
		if err := json.NewEncoder(&want).Encode(plain); err != nil {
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
	r := Report{Nodes: NodesOf(make([]Node, 10000)...)}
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
