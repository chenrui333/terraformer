// SPDX-License-Identifier: Apache-2.0
package terraformoutput

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"cloud.google.com/go/storage"
)

type BucketState struct {
	Name string
}

// BucketName is the canonical name for ownership, backend configuration and GCS.
func (b BucketState) BucketName() string { return strings.TrimPrefix(b.Name, "gs://") }

// BackendConfig is shared by the GCS backend and terraform_remote_state.config.
func (b BucketState) BackendConfig(path string) map[string]interface{} {
	return map[string]interface{}{
		"bucket": b.BucketName(),
		"prefix": b.BucketPrefix(path),
	}
}

func (b BucketState) BucketGetTfData(path string) interface{} {
	return map[string]interface{}{
		"terraform": map[string]interface{}{
			"backend": map[string]interface{}{"gcs": b.BackendConfig(path)},
		},
	}
}

func (b BucketState) BucketPrefix(path string) string {
	return strings.TrimSuffix(path, "/")
}

const publicationKey = "terraformer-publication"

type remoteState struct {
	Bucket  string `json:"bucket"`
	Key     string `json:"key"`
	Prior   int64  `json:"prior_generation"`
	Attempt string `json:"attempt"`
	Written int64  `json:"written_generation"`
	object  *storage.ObjectHandle
}

// The caller owns the client even on errors so that it can roll back before
// closing it. A missing local manifest grants create-only access, never update.
func (b BucketState) prepare(ctx context.Context, transactions []*transaction) (io.Closer, error) {
	client, err := storage.NewClient(ctx)
	if err != nil {
		return nil, err
	}
	bucket := client.Bucket(b.BucketName())
	for _, tx := range transactions {
		key := b.BucketPrefix(tx.root.Name()) + "/default.tfstate"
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

func (remote *remoteState) backup(ctx context.Context, root *os.Root, expected string) error {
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
		return errors.New("refusing to overwrite modified remote state")
	}
	remote.Prior = reader.Attrs.Generation
	if remote.Prior <= 0 {
		return errors.New("cannot replace state without a prior generation")
	}
	return nil
}

func writeObject(ctx context.Context, object *storage.ObjectHandle, root *os.Root, file, attempt string) (int64, error) {
	f, err := root.Open(file)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	writer := object.NewWriter(ctx)
	if attempt != "" {
		writer.Metadata = map[string]string{publicationKey: attempt}
	}
	_, err = io.Copy(writer, f)
	if err := errors.Join(err, f.Close()); err != nil {
		// Close alone would commit a truncated upload after a local read error.
		cancel()
		return 0, errors.Join(err, writer.Close())
	}
	if err := writer.Close(); err != nil {
		return 0, err
	}
	return writer.Attrs().Generation, nil
}

func (remote *remoteState) upload(ctx context.Context, tx *transaction) error {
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
	target := remote.object.If(storage.Conditions{DoesNotExist: remote.Prior == 0, GenerationMatch: remote.Prior})
	var err error
	remote.Written, err = writeObject(ctx, target, tx.root, staged+stateName, remote.Attempt)
	if err != nil {
		return err
	}
	if remote.Written <= 0 {
		return errors.New("upload did not confirm a generation")
	}
	return tx.save()
}

// prepareRecovery checks every remote before changing any destination. A journal
// cannot authorize an arbitrary bucket or key; both come from the operator.
func (b BucketState) prepareRecovery(ctx context.Context, transactions []*transaction) (io.Closer, error) {
	for _, tx := range transactions {
		remote := tx.Remote
		key := b.BucketPrefix(tx.root.Name()) + "/default.tfstate"
		if remote == nil || remote.Bucket != b.BucketName() || remote.Key != key ||
			remote.Prior < 0 || (remote.Prior == 0) != (tx.Old.Remote == "") ||
			remote.Written < 0 || (remote.Written != 0 && remote.Attempt == "") {
			return nil, fmt.Errorf("invalid or mismatched GCS recovery target for %s", tx.root.Name())
		}
	}
	client, err := storage.NewClient(ctx)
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
		if remote.Attempt != "" && remote.Prior != 0 {
			if err := tx.verify(backup+stateName, tx.Old.Remote); err != nil {
				return client, err
			}
		}
	}
	return client, nil
}

// A copied GCS object can inherit custom metadata. If an acknowledgement was
// lost, check the bytes of the candidate generation as well as its marker.
func (remote *remoteState) confirm(ctx context.Context, generation int64, expected string) error {
	r, err := remote.object.If(storage.Conditions{GenerationMatch: generation}).NewReader(ctx)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, r)
	if err := errors.Join(err, r.Close()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != expected {
		return errors.New("remote state changed despite matching publication marker")
	}
	return nil
}

func (remote *remoteState) inspect(ctx context.Context, recovery *transaction) error {
	attrs, err := remote.object.Attrs(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) && remote.Prior == 0 {
		remote.Attempt = "" // Never created, or already undone.
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot determine whether state upload committed: %w", err)
	}
	if attrs.Generation <= 0 {
		return errors.New("cannot roll back state without a generation")
	}
	marker := attrs.Metadata[publicationKey]
	if attrs.Generation == remote.Prior {
		remote.Attempt = "" // The upload never took effect.
		return nil
	}
	if recovery != nil && remote.Prior != 0 && marker == "undo-"+remote.Attempt {
		remote.Attempt = "" // Recovery itself may have been interrupted.
		return remote.confirm(ctx, attrs.Generation, recovery.Old.Remote)
	}
	if marker != remote.Attempt || (remote.Written != 0 && remote.Written != attrs.Generation) {
		if recovery != nil {
			return errors.New("remote state changed; refusing to undo another writer's generation")
		}
		// An unconfirmed upload which lost its precondition did not acquire
		// ownership of the object that caused the failure.
		remote.Attempt = ""
		return nil
	}
	if recovery != nil && remote.Written == 0 {
		if err := remote.confirm(ctx, attrs.Generation, recovery.Next.Remote); err != nil {
			return err
		}
	}
	remote.Written = attrs.Generation
	return nil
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
		if err := remote.inspect(ctx, nil); err != nil || remote.Attempt == "" {
			return err
		}
	}
	target := remote.object.If(storage.Conditions{GenerationMatch: remote.Written})
	if remote.Prior == 0 {
		return target.Delete(ctx)
	}
	if err := tx.verify(backup+stateName, tx.Old.Remote); err != nil {
		return err
	}
	_, err := writeObject(ctx, target, tx.root, backup+stateName, "undo-"+remote.Attempt)
	return err
}
