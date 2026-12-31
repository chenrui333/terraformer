//go:build !tfm_local

// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// uploadSession is a state that arrives in several requests.
type uploadSession struct {
	name, match, metadata, marker string
	data                          strings.Builder
	stored                        int // Generation, once complete.
}

func checksum(data string) string {
	sum := crc32.Checksum([]byte(data), crc32.MakeTable(crc32.Castagnoli))
	return base64.StdEncoding.EncodeToString(binary.BigEndian.AppendUint32(nil, sum))
}

// receive accepts an upload like GCS: whole, or as the start of a session.
func (b *fakeBucket) receive(t *testing.T, w http.ResponseWriter, r *http.Request, name string) {
	t.Helper()
	query := r.URL.Query()
	session := &uploadSession{name: name, match: query.Get("ifGenerationMatch"), metadata: query.Get("ifMetagenerationMatch")}
	var object struct {
		Metadata map[string]string
		CRC32C   string
	}
	if query.Get("uploadType") == "resumable" {
		if err := json.NewDecoder(r.Body).Decode(&object); err != nil {
			t.Error(err)
		}
		session.marker = object.Metadata[publicationKey]
		id := strconv.Itoa(len(b.sessions) + 1)
		b.sessions[id] = session
		w.Header().Set("Location", "http://"+r.Host+"/session?upload_id="+id)
		return
	}
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		t.Error(err)
		return
	}
	body := multipart.NewReader(r.Body, params["boundary"])
	part, err := body.NextPart()
	if err == nil {
		err = json.NewDecoder(part).Decode(&object)
	}
	if err == nil {
		part, err = body.NextPart()
	}
	if err == nil {
		_, err = io.Copy(&session.data, part)
	}
	if err != nil {
		t.Error(err)
		return
	}
	session.marker = object.Metadata[publicationKey]
	b.finish(t, w, session, object.CRC32C)
}

// resume accepts the next part of a session.
func (b *fakeBucket) resume(t *testing.T, w http.ResponseWriter, r *http.Request, session *uploadSession) {
	t.Helper()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		t.Error(err)
		return
	}
	span, total, _ := strings.Cut(strings.TrimPrefix(r.Header.Get("Content-Range"), "bytes "), "/")
	first, _, _ := strings.Cut(span, "-")
	// A repeated request sends the same part again.
	if offset, err := strconv.Atoi(first); err == nil && offset == session.data.Len() {
		session.data.Write(data)
	} else if err == nil && offset+len(data) != session.data.Len() {
		t.Errorf("part at %d, but %d bytes arrived before", offset, session.data.Len())
	}
	if total == "*" {
		w.Header().Set("X-Http-Status-Code-Override", "308")
		w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", session.data.Len()-1))
		return
	}
	b.finish(t, w, session, strings.TrimPrefix(r.Header.Get("X-Goog-Hash"), "crc32c="))
}

func (b *fakeBucket) finish(t *testing.T, w http.ResponseWriter, session *uploadSession, sum string) {
	t.Helper()
	b.requests = append(b.requests, session.match+" "+session.marker)
	status, lost, replace := 0, false, false
	if b.answer != nil {
		status, lost, replace = b.answer(len(b.requests))
	}
	data := session.data.String()
	if b.corrupt {
		b.corrupt = false
		data = strings.Replace(data, "after", "aft3r", 1)
	}
	if !replace || lost {
		object := b.objects[session.name]
		switch {
		case session.stored != 0: // Repeated after a lost answer.
		case session.match == "" || session.match != strconv.Itoa(object.generation) ||
			session.metadata != "" && session.metadata != strconv.Itoa(object.metageneration):
			http.Error(w, "generation", http.StatusPreconditionFailed)
			return
		case sum != checksum(data):
			http.Error(w, fmt.Sprintf("checksum %q", sum), http.StatusBadRequest)
			return
		default:
			b.uploads++
			b.last++
			session.stored = b.last
			b.objects[session.name] = storedObject{b.last, 1, session.marker, data}
		}
	}
	switch {
	case replace && status == 0:
		panic(http.ErrAbortHandler)
	case replace:
		http.Error(w, "injected", status)
	default:
		fmt.Fprintf(w, `{"generation":"%d","metageneration":"1"}`, session.stored)
	}
}

// largeState makes the client send the state in several requests.
func largeState(g Generation) Generation {
	render := g.Render
	g.Render = func(stage string) ([]byte, error) {
		state, err := render(stage)
		padding := `[{"instances":[{"attributes":{"padding":"` + strings.Repeat("x", 17<<20) + `"}}],`
		return []byte(strings.Replace(string(state), `[{`, padding, 1)), err
	}
	return g
}

// Each upload names the generation that it replaces, carries a checksum, and is
// repeated only for errors that can pass. Whatever the answer is, the output is
// whole, and only an upload without an answer that creates a state stays open.
func TestUploadAnswers(t *testing.T) {
	status := func(code int, lost bool, times int) func(int) (int, bool, bool) {
		return func(request int) (int, bool, bool) { return code, lost, request <= times }
	}
	const published, undone, unknown = "published", "undone", "unknown"
	for _, tc := range []struct {
		name     string
		answer   func(int) (int, bool, bool)
		corrupt  bool
		existing bool
		large    bool
		requests int // With the same generation and marker.
		want     string
	}{
		{name: "whole", existing: true, requests: 1, want: published},
		{name: "in parts", large: true, requests: 1, want: published},
		{name: "in parts over old state", large: true, existing: true, requests: 1, want: published},
		{name: "rate limit", answer: status(http.StatusTooManyRequests, false, 1), requests: 2, want: published},
		{name: "busy in parts", answer: status(http.StatusServiceUnavailable, false, 1), large: true, requests: 2, want: published},
		{name: "busy too long over old state", answer: status(http.StatusServiceUnavailable, false, 3), existing: true, requests: 3, want: undone},
		{name: "denied", answer: status(http.StatusForbidden, false, 1), requests: 1, want: undone},
		{name: "denied over old state", answer: status(http.StatusForbidden, false, 1), existing: true, requests: 1, want: undone},
		{name: "damaged on its way", corrupt: true, requests: 1, want: undone},
		{name: "damaged on its way in parts", corrupt: true, large: true, existing: true, requests: 1, want: undone},
		{name: "lost answer", answer: status(http.StatusServiceUnavailable, true, 1), requests: 2, want: undone},
		{name: "lost answer over old state", answer: status(http.StatusServiceUnavailable, true, 1), existing: true, requests: 2, want: undone},
		{name: "lost answer in parts", answer: status(http.StatusServiceUnavailable, true, 1), large: true, requests: 2, want: published},
		{name: "closed connection over old state", answer: status(0, true, 1), existing: true, want: undone},
		{name: "refused after a repetition", answer: func(request int) (int, bool, bool) {
			return []int{http.StatusServiceUnavailable, http.StatusForbidden}[min(request, 2)-1], false, request <= 2
		}, requests: 2, want: unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote, paths, bucket := startBucket(t), stagedPaths(t, 1, false), &BucketState{Name: "example"}
			key, expected := bucket.stateKey(paths[0]), "0"
			if tc.existing {
				if err := Publish(t.Context(), batch(paths, "before"), bucket); err != nil {
					t.Fatal(err)
				}
				expected = strconv.Itoa(remote.objects[key].generation)
			}
			before, files := remote.objects[key].data, generated(t, paths)
			remote.requests, remote.answer, remote.corrupt = nil, tc.answer, tc.corrupt
			next := batch(paths, "after")
			if tc.large {
				next[0] = largeState(next[0])
			}
			err := Publish(t.Context(), next, bucket)
			sent := remote.requests
			if i := slices.IndexFunc(sent, func(s string) bool { return strings.Contains(s, " undo-") }); i >= 0 {
				sent = sent[:i]
			}
			if tc.requests != 0 && len(sent) != tc.requests || len(slices.Compact(slices.Clone(sent))) != 1 || !strings.HasPrefix(sent[0], expected+" ") {
				t.Errorf("requests %q, want %d for generation %s", sent, tc.requests, expected)
			}
			if (len(remote.sessions) != 0) != tc.large {
				t.Errorf("%d uploads in parts", len(remote.sessions))
			}
			now := remote.objects[key].data
			switch tc.want {
			case published:
				if err != nil || !strings.Contains(now, `"after"`) || hasJournal(paths) || maps.Equal(files, generated(t, paths)) {
					t.Errorf("not published: %v", err)
				}
			case undone, unknown:
				if err == nil || now != before || !maps.Equal(files, generated(t, paths)) {
					t.Errorf("did not keep the old output: %v", err)
				}
				if hasJournal(paths) != (tc.want == unknown) {
					t.Errorf("journal %v: %v", hasJournal(paths), err)
				}
			}
			if tc.want == unknown {
				if !strings.Contains(err.Error(), "gs://example/"+key) || !strings.Contains(err.Error(), "outcome unknown") {
					t.Errorf("got %v", err)
				}
				return
			}
			remote.answer = nil
			if err := Publish(t.Context(), next, bucket); err != nil || !strings.Contains(remote.objects[key].data, `"after"`) {
				t.Errorf("the same import again: %v", err)
			}
		})
	}
}

// A state that is damaged on its way back must not become the backup.
func TestDamagedDownload(t *testing.T) {
	remote, paths, bucket := startBucket(t), stagedPaths(t, 1, false), &BucketState{Name: "example"}
	if err := Publish(t.Context(), batch(paths, "before"), bucket); err != nil {
		t.Fatal(err)
	}
	key, files := bucket.stateKey(paths[0]), generated(t, paths)
	object := remote.objects[key]
	damaged := object
	damaged.data = damaged.data[:len(damaged.data)/2]
	remote.objects[key] = damaged
	uploads := remote.uploads
	for name, err := range map[string]error{
		"check":   Preflight(t.Context(), batch(paths, "after"), bucket),
		"publish": Publish(t.Context(), batch(paths, "after"), bucket),
	} {
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if remote.uploads != uploads || hasJournal(paths) || !maps.Equal(files, generated(t, paths)) {
		t.Error("changed the output")
	}
	remote.objects[key] = object
	if err := Publish(t.Context(), batch(paths, "after"), bucket); err != nil {
		t.Errorf("the same import again: %v", err)
	}
}

// Local faults and SIGTERM with bucket state. The files and the states of all
// folders must stay together, and each error must show the way out. A fault that
// stays can also prevent the record of the answer to a first upload.
func TestBucketPublicationFaults(t *testing.T) {
	bucket := &BucketState{Name: "example"}
	remote, first := startBucket(t), emptyOrCopied(t, nil)
	if err := Publish(t.Context(), batch(first, "before"), bucket); err != nil {
		t.Fatal(err)
	}
	earlier := generated(t, first)
	for name, inject := range publicationFaults {
		for existing, files := range map[bool]map[string]string{false: {}, true: earlier} {
			t.Run(fmt.Sprintf("%s existing=%v", name, existing), func(t *testing.T) {
				unknown := 0
				defer func() { t.Logf("%d unknown", unknown) }()
				for step, finished := 0, false; !finished; step += stride() {
					paths, states := emptyOrCopied(t, files), map[string]storedObject{}
					for i, path := range paths {
						if existing {
							states[bucket.stateKey(path)] = remote.objects[bucket.stateKey(first[i])]
						}
					}
					remote := startBucket(t)
					maps.Copy(remote.objects, states)
					remote.last = 100
					var err error
					finished, err = publishWithFault(t, step, paths, bucket, inject)
					if finished && err != nil {
						t.Fatal(err)
					}
					if hasJournal(paths) {
						if err != nil && !strings.Contains(err.Error(), "terraformer recover --bucket ") {
							t.Errorf("change %d: no way out: %v", step, err)
						}
						recovery := Recover(t.Context(), paths, bucket)
						if recovery != nil && inject != nil && !existing && strings.Contains(recovery.Error(), "outcome unknown") && hasJournal(paths) && len(remote.objects) == 0 {
							unknown++
							continue
						}
						if recovery != nil {
							t.Fatalf("change %d: recovery: %v", step, recovery)
						}
					}
					if err == nil { // A fault after the decision concerns only the journal.
						live := generated(t, paths)
						if strings.Count(remote.states(), `"after"`) != 2 || live[filepath.Join("0", "after.tf")] == "" || live[filepath.Join("1", "after.tf")] == "" || hasJournal(paths) {
							t.Fatalf("change %d: not published: %v, %s", step, live, remote.states())
						}
						continue
					}
					same := maps.EqualFunc(states, remote.objects, func(a, b storedObject) bool { return a.data == b.data })
					if !same || !maps.Equal(files, generated(t, paths)) || hasJournal(paths) {
						t.Fatalf("change %d: did not keep the old output: %v, %s", step, err, remote.states())
					}
				}
			})
		}
	}
}

// Recovery writes the old state back. If it cannot record that, it must accept
// its own work the next time, and never undo the change of another program.
func TestRepeatedBucketRecovery(t *testing.T) {
	bucket := &BucketState{Name: "example"}
	denied := func(string) error { return os.ErrPermission } // Like a process that is gone.
	recoveries := 0
	for step, finished := 0, false; !finished; step += stride() {
		remote, paths := startBucket(t), emptyOrCopied(t, nil)
		if err := Publish(t.Context(), batch(paths, "before"), bucket); err != nil {
			t.Fatal(err)
		}
		files, states := generated(t, paths), remote.states()
		var err error
		if finished, err = publishWithFault(t, step, paths, bucket, denied); err == nil {
			files, states = generated(t, paths), remote.states()
		}
		for stop := 0; hasJournal(paths); stop++ {
			from(t, stop, denied)
			err := Recover(t.Context(), paths, bucket)
			fault = nil
			recoveries++
			if err == nil && hasJournal(paths) || stop > 200 {
				t.Fatalf("change %d: recovery with %d changes: %v", step, stop, err)
			}
		}
		if !maps.Equal(files, generated(t, paths)) || sorted(states) != sorted(remote.states()) {
			t.Fatalf("change %d: recovery chose other output: %s, want %s", step, remote.states(), states)
		}
		now := maps.Clone(remote.objects)
		if err := Recover(t.Context(), paths, bucket); err == nil || !maps.Equal(now, remote.objects) {
			t.Errorf("change %d: recovered twice: %v", step, err)
		}
	}
	t.Logf("%d recoveries", recoveries)
}

// sorted makes the states of a map comparable.
func sorted(states string) string {
	lines := strings.Split(states, "\n")
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// lateContext is cancelled right after somebody has checked it.
type lateContext struct {
	context.Context
	cancel func()
	armed  bool
}

func (c *lateContext) Err() error {
	err := c.Context.Err()
	if c.armed {
		c.armed = false
		c.cancel()
	}
	return err
}

// An upload that stops before its last request cannot create an object. It must
// not leave a journal that waits for an answer.
func TestUploadStopsBeforeItsEnd(t *testing.T) {
	for _, tc := range []string{"cancelled before", "cancelled while reading", "cancelled between parts", "damaged file", "lost file"} {
		t.Run(tc, func(t *testing.T) {
			remote, paths, bucket := startBucket(t), stagedPaths(t, 1, false), &BucketState{Name: "example"}
			live, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := &lateContext{Context: live, cancel: cancel}
			next := batch(paths, "after")
			if tc == "cancelled between parts" {
				next[0] = largeState(next[0])
				remote.arrival = cancel
			}
			state := filepath.Join(paths[0], staged, stateName)
			recorded := false
			fault = func(op, name string) error {
				if recorded || op != "rename" || name != intentFile {
					return nil
				}
				recorded = true // The next step is the upload.
				switch tc {
				case "cancelled before":
					cancel()
				case "cancelled while reading":
					ctx.armed = true
				case "damaged file":
					return os.WriteFile(state, []byte("{}"), 0o600)
				case "lost file":
					return os.Remove(state)
				}
				return nil
			}
			defer func() { fault = nil }()
			err := Publish(ctx, next, bucket)
			fault = nil
			if err == nil || !recorded || hasJournal(paths) || len(generated(t, paths)) != 0 || len(remote.objects) != 0 || len(remote.requests) != 0 {
				t.Errorf("recorded %v, journal %v, requests %q: %v", recorded, hasJournal(paths), remote.requests, err)
			}
			if hasJournal(paths) {
				return
			}
			if err := Publish(t.Context(), next, bucket); err != nil {
				t.Errorf("the same import again: %v", err)
			}
		})
	}
}
