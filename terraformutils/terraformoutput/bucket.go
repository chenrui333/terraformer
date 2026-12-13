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

// BackendConfig is shared by the GCS backend and terraform_remote_state.config.
func (b BucketState) BackendConfig(path string) map[string]interface{} {
	return map[string]interface{}{
		"bucket": strings.TrimPrefix(b.Name, "gs://"),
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
	object  *storage.ObjectHandle
	prior   int64
	written int64
	attempt string
}

// The caller owns the client even on errors so that it can roll back before
// closing it. A missing local manifest grants create-only access, never update.
func (b BucketState) prepare(ctx context.Context, transactions []*transaction) (io.Closer, error) {
	client, err := storage.NewClient(ctx)
	if err != nil {
		return nil, err
	}
	bucket := client.Bucket(strings.TrimPrefix(b.Name, "gs://"))
	for _, tx := range transactions {
		key := b.BucketPrefix(tx.root.Name()) + "/default.tfstate"
		tx.remote = &remoteState{object: bucket.Object(key)}
		if tx.old.Remote == "" {
			continue
		}
		if err := tx.remote.backup(ctx, tx.root, tx.old.Remote); err != nil {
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
	if err := errors.Join(err, f.Close(), reader.Close()); err != nil {
		return err
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != expected {
		return errors.New("refusing to overwrite modified remote state")
	}
	remote.prior = reader.Attrs.Generation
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

func (remote *remoteState) upload(ctx context.Context, root *os.Root) error {
	target := remote.object.If(storage.Conditions{DoesNotExist: remote.prior == 0, GenerationMatch: remote.prior})
	var err error
	remote.attempt = rand.Text()
	remote.written, err = writeObject(ctx, target, root, staged+stateName, remote.attempt)
	return err
}

func (remote *remoteState) rollback(ctx context.Context, root *os.Root) error {
	if remote.attempt == "" {
		return nil
	}
	// A cancellation should stop new writes, but not strand a prior successful
	// upload. Never undo a different writer's generation.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if remote.written == 0 {
		// Close can fail after the server committed the write, including when
		// a retry loses its precondition. Never undo someone else's object.
		attrs, err := remote.object.Attrs(ctx)
		if errors.Is(err, storage.ErrObjectNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("cannot determine whether state upload committed: %w", err)
		}
		if attrs.Metadata[publicationKey] != remote.attempt {
			return nil
		}
		if attrs.Generation == 0 {
			return errors.New("cannot roll back state without a generation")
		}
		remote.written = attrs.Generation
	}
	target := remote.object.If(storage.Conditions{GenerationMatch: remote.written})
	if remote.prior == 0 {
		return target.Delete(ctx)
	}
	_, err := writeObject(ctx, target, root, backup+stateName, "")
	return err
}
