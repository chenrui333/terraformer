//go:build !tfm_local

// SPDX-License-Identifier: Apache-2.0
package terraformoutput

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/googleapi"
)

const bucketEnabled = true

var errModifiedRemote = errors.New("refusing to overwrite modified remote state")

const publicationKey = "terraformer-publication"

// An empty Attempt means no upload started. Once saved, an Attempt without
// a Written generation is durably ambiguous, including after a process crash.
type remoteState struct {
	Bucket    string `json:"bucket"`
	Key       string `json:"key"`
	Prior     int64  `json:"prior_generation"`
	PriorMeta int64  `json:"prior_metageneration,omitempty"` // Unknown before v0.23.0.
	Attempt   string `json:"attempt"`
	Written   int64  `json:"written_generation"`
	object    *storage.ObjectHandle
	rejected  bool
	submitted bool // The last request of the current upload may have been sent.
}

// The attempt marker is saved before a request can be sent.
func (remote *remoteState) started() bool { return remote.Attempt != "" || remote.Written != 0 }

func newBucketClient(ctx context.Context) (*storage.Client, error) {
	client, err := storage.NewClient(ctx)
	if err != nil {
		return nil, err
	}
	// The SDK otherwise retries idempotent requests indefinitely while the
	// transaction holds the destination locks. Keep its transient-error policy.
	client.SetRetry(storage.WithMaxAttempts(3))
	return client, nil
}

func (b BucketState) stateKey(dir string) string {
	return path.Join(b.BucketPrefix(dir), "default.tfstate")
}

// The caller owns the client even on errors so that it can roll back before
// closing it. A missing local manifest grants create-only access, never update.
func (b BucketState) prepare(ctx context.Context, transactions []*transaction) (io.Closer, error) {
	client, err := newBucketClient(ctx)
	if err != nil {
		return nil, err
	}
	bucket := client.Bucket(b.BucketName())
	keys := make(map[string]bool, len(transactions))
	for _, tx := range transactions {
		key := b.stateKey(tx.root.Name())
		if keys[key] {
			return client, fmt.Errorf("duplicate GCS state key %q", key)
		}
		keys[key] = true
		tx.Remote = &remoteState{Bucket: b.BucketName(), Key: key, object: bucket.Object(key)}
		if tx.Old.Remote == "" {
			continue
		}
		if err := tx.Remote.backup(ctx, tx.root, tx.Old.Remote); err != nil {
			return client, fmt.Errorf("checking previous remote state %s: %w", key, err)
		}
	}
	return client, nil
}

// check compares each state with the digest of the earlier output, or requires
// that there is none. Only a write can prove the permission to write.
func (b BucketState) check(ctx context.Context, paths, states []string) (err error) {
	client, err := newBucketClient(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, client.Close()) }()
	for i, dir := range paths {
		remote := &remoteState{Bucket: b.BucketName(), Key: b.stateKey(dir)}
		remote.object = client.Bucket(remote.Bucket).Object(remote.Key)
		if err := remote.check(ctx, states[i]); err != nil {
			return fmt.Errorf("checking %s: %w", remote.url(), err)
		}
	}
	return nil
}

func (remote *remoteState) check(ctx context.Context, expected string) error {
	if expected == "" {
		_, err := remote.object.Attrs(ctx)
		var denied *googleapi.Error
		switch {
		case err == nil:
			return errors.New("refusing to overwrite unmanaged state; use a separate destination")
		case errors.Is(err, storage.ErrObjectNotExist):
			return nil
		case errors.As(err, &denied) && denied.Code == http.StatusForbidden:
			return nil // Creating an object needs no permission to read it.
		}
		return err
	}
	reader, err := remote.object.NewReader(ctx)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, reader)
	if err := errors.Join(err, reader.Close()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != expected {
		return errModifiedRemote
	}
	return nil
}

func (remote *remoteState) backup(ctx context.Context, root outputRoot, expected string) error {
	reader, err := remote.object.NewReader(ctx)
	if err != nil {
		return err
	}
	f, err := root.OpenFile(backup+stateName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.Join(err, reader.Close())
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), reader)
	if err := errors.Join(err, f.Sync(), f.Close(), reader.Close()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != expected {
		return errModifiedRemote
	}
	remote.Prior = reader.Attrs.Generation
	remote.PriorMeta = reader.Attrs.Metageneration
	if remote.Prior <= 0 {
		return errors.New("cannot replace state without a prior generation")
	}
	return nil
}

func (remote *remoteState) writeObject(ctx context.Context, tx *transaction, cond storage.Conditions, file, expected, attempt string) (int64, error) {
	remote.submitted = false
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	f, err := tx.openRegular(file)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	writer := remote.object.If(cond).NewWriter(ctx)
	writer.Metadata = map[string]string{publicationKey: attempt}
	// The staged file or backup can still change after preflight. Check the
	// bytes actually sent before letting Close finalize the object.
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(writer, h), f)
	if err == nil && fmt.Sprintf("%x", h.Sum(nil)) != expected {
		err = fmt.Errorf("state file changed during upload: %s", file)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		cancel()
		return 0, errors.Join(err, writer.Close())
	}
	// GCS creates the object only with the last request. The client cannot know
	// which one that is, and does not send it, before Close.
	remote.submitted = true
	if err := writer.Close(); err != nil {
		return 0, err
	}
	attrs := writer.Attrs()
	if attrs.Generation <= 0 || attrs.Generation == cond.GenerationMatch || attrs.Metageneration > 1 {
		return 0, errors.New("upload did not confirm a new generation")
	}
	return attrs.Generation, nil
}

func (remote *remoteState) upload(ctx context.Context, tx *transaction) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := tx.verify(staged+stateName, tx.Next.Remote); err != nil {
		return err
	}
	// Close may fail, or the process may stop before recording its response.
	// Persist the same unique marker that will be sent with the object.
	remote.Attempt = rand.Text()
	if err := tx.save(); err != nil {
		remote.Attempt = ""
		return err
	}
	// A final 412 does not disprove a commit by an earlier timed-out
	// request. Track retries on this object without changing SDK policy.
	var retried atomic.Bool
	remote.object = remote.object.Retryer(storage.WithErrorFunc(func(err error) bool {
		if !storage.ShouldRetry(err) {
			return false
		}
		retried.Store(true)
		return true
	}))
	cond := storage.Conditions{DoesNotExist: remote.Prior == 0, GenerationMatch: remote.Prior, MetagenerationMatch: remote.PriorMeta}
	var err error
	remote.Written, err = remote.writeObject(ctx, tx, cond, staged+stateName, tx.Next.Remote, remote.Attempt)
	if err != nil && !remote.submitted {
		remote.Attempt = "" // There is no answer to wait for.
		return errors.Join(err, tx.save())
	}
	if err != nil {
		var apiErr *googleapi.Error
		remote.rejected = !retried.Load() && errors.As(err, &apiErr) && apiErr.Code >= http.StatusBadRequest &&
			apiErr.Code < http.StatusInternalServerError && !storage.ShouldRetry(err)
		return err
	}
	return tx.save()
}

// prepareRecovery checks every remote before changing any destination. A journal
// cannot authorize an arbitrary bucket or key; both come from the operator.
func (b BucketState) prepareRecovery(ctx context.Context, transactions []*transaction) (io.Closer, error) {
	needsClient := false
	for _, tx := range transactions {
		remote := tx.Remote
		// Journals written before prefix normalization used the exact local
		// spelling. Only the operator's original path can authorize that key.
		dir := tx.root.Name()
		legacyKey := strings.TrimSuffix(dir, "/") + "/default.tfstate"
		if remote == nil || remote.Bucket != b.BucketName() || (remote.Key != b.stateKey(dir) && remote.Key != legacyKey) ||
			remote.Prior < 0 || remote.PriorMeta < 0 || (remote.Prior == 0) != (tx.Old.Remote == "") ||
			remote.Written < 0 || (remote.Written != 0 && (remote.Attempt == "" || remote.Written == remote.Prior)) {
			return nil, fmt.Errorf("invalid or mismatched GCS recovery target for %s", tx.root.Name())
		}
		needsClient = needsClient || remote.Attempt != ""
	}
	if !needsClient {
		return nil, nil
	}
	client, err := newBucketClient(ctx)
	if err != nil {
		return nil, err
	}
	for _, tx := range transactions {
		remote := tx.Remote
		if remote.Attempt == "" {
			continue
		}
		remote.object = client.Bucket(b.BucketName()).Object(remote.Key)
		if err := remote.inspect(ctx, tx); err != nil {
			return client, fmt.Errorf("checking gs://%s/%s: %w", remote.Bucket, remote.Key, err)
		}
	}
	return client, nil
}

// A copied GCS object can inherit custom metadata. Verify the actual bytes
// whenever ownership is inferred from a marker or an interrupted journal.
func (remote *remoteState) confirm(ctx context.Context, attrs *storage.ObjectAttrs, expected string) error {
	// New GCS generations start at metageneration 1. A later metadata
	// edit can add or preserve our marker without changing the bytes.
	if attrs.Metageneration > 1 {
		return errors.New("remote state metadata changed after publication")
	}
	attrs.Metageneration = 1
	return remote.compare(ctx, attrs, expected)
}

// compare reads exactly the inspected object, with its metadata unchanged.
func (remote *remoteState) compare(ctx context.Context, attrs *storage.ObjectAttrs, expected string) error {
	cond := storage.Conditions{GenerationMatch: attrs.Generation, MetagenerationMatch: attrs.Metageneration}
	r, err := remote.object.If(cond).NewReader(ctx)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, r)
	if err := errors.Join(err, r.Close()); err != nil {
		return err
	}
	if r.Attrs.Generation != attrs.Generation || fmt.Sprintf("%x", h.Sum(nil)) != expected {
		return errors.New("the content of the remote state does not match the journal")
	}
	return nil
}

func (remote *remoteState) inspect(ctx context.Context, tx *transaction) error {
	attrs, err := remote.object.Attrs(ctx)
	missing := errors.Is(err, storage.ErrObjectNotExist) && remote.Prior == 0
	if err != nil && !missing {
		return fmt.Errorf("cannot determine whether state upload committed: %w", err)
	}
	if !missing && attrs.Generation <= 0 {
		return errors.New("cannot roll back state without a generation")
	}
	if missing && remote.Written != 0 {
		remote.Attempt = "" // The confirmed creation has already been undone.
		return nil
	}
	if missing {
		return remote.unknown(tx, "It can still create the object, or the object may never appear. If it appears, recover again to undo it. "+
			"To import now, use another output folder, which has another object")
	}
	if attrs.Generation == remote.Prior {
		if remote.PriorMeta == 0 || remote.rejected {
			return remote.unknown(tx, fmt.Sprintf("It can still replace generation %d, and the journal of this older version does not say "+
				"on which condition. Compare the generations of the object manually", remote.Prior))
		}
		// The numbers in a journal can be damaged. Only the content proves that
		// this is the state in the backup, and not one of another writer.
		if attrs.Metageneration < remote.PriorMeta {
			return errors.New("the journal does not match the remote state")
		}
		if err := remote.compare(ctx, attrs, tx.Old.Remote); err != nil {
			return err
		}
		// A metageneration only grows. After an edit of the metadata, the
		// upload can never succeed. Otherwise rollback competes with it, under
		// the same conditions as this comparison.
		if attrs.Metageneration != remote.PriorMeta {
			remote.Attempt = ""
		}
		return nil
	}
	marker := attrs.Metadata[publicationKey]
	if remote.Prior != 0 && marker == "undo-"+remote.Attempt && attrs.Generation != remote.Written {
		if err := remote.confirm(ctx, attrs, tx.Old.Remote); err != nil {
			return err
		}
		remote.Attempt = "" // Recovery itself may have been interrupted.
		return nil
	}
	if marker != remote.Attempt || (remote.Written != 0 && remote.Written != attrs.Generation) {
		if remote.Written == 0 {
			return remote.unknown(tx, fmt.Sprintf("Another program wrote generation %d. Compare the generations of the object manually", attrs.Generation))
		}
		return errors.New("remote state changed; refusing to undo another writer's generation")
	}
	if err := remote.confirm(ctx, attrs, tx.Next.Remote); err != nil {
		return err
	}
	if remote.Written == 0 {
		return remote.pinGeneration(tx, attrs.Generation)
	}
	return nil
}

// Absence of an object, or a generation of another writer, cannot rule out the
// request. Only a direct rejection observed by the original writer can.
func (remote *remoteState) unknown(tx *transaction, advice string) error {
	if !remote.rejected {
		return fmt.Errorf("GCS upload outcome unknown: the upload to %s may have been sent, and no answer was recorded. "+
			"Keep the journal and the backup in %s. %s", remote.url(), tx.root.Name(), advice)
	}
	// Another destination may fail rollback, requiring recovery of this batch.
	remote.Attempt = ""
	return tx.save()
}

func (remote *remoteState) url() string { return "gs://" + remote.Bucket + "/" + remote.Key }

// A failed conditional undo must not let a later recovery adopt a newer
// copy with identical metadata and bytes. Pin the observed generation first.
func (remote *remoteState) pinGeneration(tx *transaction, generation int64) error {
	// A crash in save may leave a partial temporary file, or a complete one
	// carrying a generation that never reached intent.json. The latter may
	// veto an undo, but never authorizes one.
	if tx.pending != nil {
		if err := tx.guard(); err != nil {
			return err
		}
		// Open for sync as well as reading: the previous writer could
		// have stopped after the final byte but before flushing the file.
		f, err := tx.root.OpenFile(pendingFile, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		if info, err := f.Stat(); err != nil || !os.SameFile(info, tx.pending) {
			return errors.Join(errors.New("pending publication record changed"), err, f.Close())
		}
		pending, err := io.ReadAll(f)
		if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
			return err
		}
		// A truncated record can already contain contradictory generation
		// digits. Compare to the exact progress update we would write.
		candidate := tx.intent
		progress := *remote
		progress.Written = generation
		candidate.Remote = &progress
		encoded, err := json.Marshal(candidate)
		if err != nil {
			return err
		}
		if bytes.Equal(encoded, bytes.TrimSuffix(pending, []byte("\n"))) {
			// Install the complete pin atomically. Never unlink the only
			// evidence of this generation before its replacement is durable.
			remote.Written, remote.rejected = generation, false
			return tx.installPending()
		}
		if !bytes.HasPrefix(encoded, pending) {
			return errors.New("conflicting pending GCS publication record")
		}
		if err := tx.removeRecord(pendingFile, tx.pending); err != nil {
			return err
		}
		tx.pending = nil
	}
	remote.Written, remote.rejected = generation, false
	return tx.save()
}

func (remote *remoteState) rollback(ctx context.Context, tx *transaction) error {
	if remote.Attempt == "" {
		return nil
	}
	// A cancellation should stop new writes, but not strand a prior successful
	// upload. Never undo a different writer's generation.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if remote.Written == 0 {
		if err := remote.inspect(ctx, tx); err != nil || remote.Attempt == "" {
			return err
		}
	}
	// Inspection can block on GCS. A generation match does not authorize
	// undo if the local lock or journal was replaced in the meantime.
	if err := tx.guard(); err != nil {
		return err
	}
	cond := storage.Conditions{GenerationMatch: remote.Written, MetagenerationMatch: 1}
	competing := remote.Written == 0
	if competing {
		// Nobody knows if the upload will arrive. It expects this generation,
		// so only one of the two writes can succeed.
		cond = storage.Conditions{GenerationMatch: remote.Prior, MetagenerationMatch: remote.PriorMeta}
	}
	var err error
	if remote.Prior == 0 {
		err = remote.object.If(cond).Delete(ctx)
	} else {
		if err := tx.verify(backup+stateName, tx.Old.Remote); err != nil {
			return err
		}
		_, err = remote.writeObject(ctx, tx, cond, backup+stateName, tx.Old.Remote, "undo-"+remote.Attempt)
	}
	if err == nil {
		return nil
	}
	// An SDK retry can return 404/412 after a successful conditional undo.
	// Accept only verified absence or a matching restored generation.
	if checkErr := remote.inspect(ctx, tx); checkErr != nil {
		return errors.Join(err, checkErr)
	}
	if competing && remote.Written != 0 {
		return remote.rollback(ctx, tx) // The upload arrived first.
	}
	if remote.Attempt != "" {
		return err
	}
	return nil
}
