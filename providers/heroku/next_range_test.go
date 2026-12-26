// SPDX-License-Identifier: Apache-2.0

package heroku

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	heroku "github.com/heroku/heroku-go/v6"
)

// heroku answers a truncated list with 206 and the range to request next.
func herokuList(w http.ResponseWriter, start, count int, next string) {
	members := make([]map[string]string, count)
	for i := range members {
		id := fmt.Sprintf("member-%d", start+i)
		members[i] = map[string]string{"id": id, "email": id + "@example.com"}
	}
	w.Header().Set("Content-Type", "application/json")
	if next != "" {
		w.Header().Set("Next-Range", next)
		w.WriteHeader(http.StatusPartialContent)
	}
	_ = json.NewEncoder(w).Encode(members)
}

func listMembers(t *testing.T, handler http.HandlerFunc) ([]string, error) {
	t.Helper()
	server := httptest.NewServer(handler)
	defer server.Close()
	g := TeamMemberGenerator{}
	g.SetArgs(map[string]any{"api_key": "test-token"})
	service := g.generateService()
	service.URL = server.URL
	resources, err := g.createResources(service, []heroku.Team{{ID: "team"}})
	ids := make([]string, len(resources))
	for i, r := range resources {
		ids[i] = r.InstanceState.ID
	}
	return ids, err
}

func TestListsFollowNextRange(t *testing.T) {
	const second, third = "id ]member-199..; max=200", "id ]member-399..; max=200"
	var ranges []string
	ids, err := listMembers(t, func(w http.ResponseWriter, r *http.Request) {
		if _, password, _ := r.BasicAuth(); password != "test-token" {
			t.Error("a page was requested without credentials")
		}
		ranges = append(ranges, r.Header.Get("Range"))
		switch r.Header.Get("Range") {
		case second:
			herokuList(w, 200, 200, third)
		case third:
			herokuList(w, 400, 1, "")
		default:
			herokuList(w, 0, 200, second)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 401 || ids[0] != "team:member-0@example.com" || ids[400] != "team:member-400@example.com" {
		t.Fatalf("got %d members from ranges %q, want 401 in order", len(ids), ranges)
	}
}

func TestIncompleteListsFail(t *testing.T) {
	calls := 0
	if _, err := listMembers(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls++; calls > 3 {
			t.Error("kept requesting a repeated range")
			herokuList(w, 0, 0, "")
			return
		}
		herokuList(w, 0, 1, "id ]member-0..")
	}); err == nil {
		t.Error("a repeated range was accepted")
	}

	_, err := listMembers(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "id .." {
			herokuList(w, 0, 200, "id ]member-199..")
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"id":"forbidden","message":"denied"}`))
	})
	if apiErr, ok := errors.AsType[heroku.Error](err); !ok || apiErr.StatusCode != http.StatusForbidden || apiErr.ID != "forbidden" || apiErr.Error() != "denied" {
		t.Errorf("error = %v, want the denial of the second page", err)
	}
}

func TestEmptyList(t *testing.T) {
	ids, err := listMembers(t, func(w http.ResponseWriter, _ *http.Request) { herokuList(w, 0, 0, "") })
	if err != nil || len(ids) != 0 {
		t.Fatalf("got %v, %v; want an empty list", ids, err)
	}
}
