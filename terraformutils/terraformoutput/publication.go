// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/gofrs/flock"

	"github.com/chenrui333/terraformer/internal/statefile"
	"github.com/chenrui333/terraformer/terraformutils"
)

const (
	manifestName = ".terraformer-manifest.json"
	journal      = ".terraformer-publish"
	staged       = journal + "/new/"
	backup       = journal + "/old/"
	stateName    = "terraform.tfstate"
)

// Generation renders one destination. Render writes configuration to the
// private staging directory and returns state for that same configuration.
type Generation struct {
	Path   string
	Owner  string
	Counts map[string]int
	// Since refuses to replace output that changed after Inspect returned this
	// Folder, except with the same output.
	Since  *Folder
	Replay bool // Editable plans cannot reproduce provider-private data or identity.
	Render func(stage string) ([]byte, error)
	// RenderResources writes configuration and returns the inventory for
	// streaming state to the reserved root instead of buffering it in Render.
	RenderResources func(stage string) ([]terraformutils.Resource, error)
	// Staged runs when the state of these resources is written. Nothing reads
	// them after that: validation compares the staged files with each other.
	Staged func()
}

type manifest struct {
	Version int               `json:"version"`
	Owner   string            `json:"owner"`
	Counts  map[string]int    `json:"resources"`
	Files   map[string]string `json:"sha256"`
	Remote  string            `json:"remote_state_sha256,omitempty"`
	// Shared maps each address that Terraformer made unique to its first name.
	Shared map[string]string `json:"shared_names,omitempty"`
}

// Remote state is staged and backed up, but it is not a local manifest entry.
func (m *manifest) hash(name string) string {
	if name == stateName && m.Remote != "" {
		return m.Remote
	}
	return m.Files[name]
}

// CheckReplacement refuses a smaller service even when growth in another
// service hides the loss in the overall resource count.
func CheckReplacement(oldOwner, owner string, old, next map[string]int) error {
	return checkPublishedScope(oldOwner, owner, old, next, false)
}

// Old journals may describe a nonempty reduction. Recovery must still be
// able to undo those writes, even though new publications refuse them.
func checkPublishedScope(oldOwner, owner string, old, next map[string]int, recovering bool) error {
	if oldOwner != owner || len(old) != len(next) {
		return errors.New("output belongs to a different import scope; use a separate destination")
	}
	for _, service := range slices.Sorted(maps.Keys(old)) {
		count := old[service]
		n, ok := next[service]
		if !ok || count < 0 || (count > 0 && n == 0) {
			return fmt.Errorf("refusing missing or empty replacement of service %q; use a separate destination", service)
		}
		if !recovering && n < count {
			return fmt.Errorf("service %q shrank from %d to %d resources; verify discovery and use a separate destination for intentional removals", service, count, n)
		}
	}
	return nil
}

type transaction struct {
	intent
	root       outputRoot
	lock       *flock.Flock
	dirs       map[string]os.FileInfo
	record     os.FileInfo
	pending    os.FileInfo
	scratch    []byte
	applied    []string
	reused     map[string]bool
	newData    bool
	replay     bool
	phase      string
	recovering bool
	unrecorded bool // The journal has contents, but no intent or decision.
	payload    []journalEntry
}

// copyBuffers lets a replay check and write its folders with one buffer.
var copyBuffers = sync.Pool{New: func() any {
	buffer := make([]byte, 32<<10)
	return &buffer
}}

// Publish is PublishBatch for callers that need no details. It only logs that
// live output still has a journal.
func Publish(ctx context.Context, generations []Generation, bucket *BucketState) error {
	live, err := PublishBatch(ctx, generations, bucket)
	if live && err != nil {
		log.Println(err)
		return nil
	}
	return err
}

// PublishBatch validates every destination before changing any of them. Each file
// replacement is atomic, not the group: on error unwind in reverse order. A
// process interruption leaves the exclusive journal and old files in place;
// never guess whether it is safe to take over another writer's journal.
//
// If the new output is live, an error is only about its journal. If the output
// or a journal needs recovery, the error is an UnfinishedError.
func PublishBatch(ctx context.Context, generations []Generation, bucket *BucketState) (live bool, err error) {
	if bucket != nil && !bucketEnabled {
		return false, errLocalOnly
	}
	if len(generations) == 0 {
		return true, nil
	}
	paths := make([]string, len(generations))
	for i, g := range generations {
		paths[i] = g.Path
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := checkDestinations(paths); err != nil {
		return false, err
	}
	// All file operations in a batch are sequential, including rollback, which
	// runs before the buffer goes back.
	scratch := copyBuffers.Get().(*[]byte)
	defer copyBuffers.Put(scratch)
	var transactions []*transaction
	var client io.Closer
	committed := false
	defer func() {
		var finishErr error
		if !committed {
			for _, tx := range slices.Backward(transactions) {
				if rollbackErr := tx.rollback(ctx); rollbackErr != nil {
					finishErr = errors.Join(finishErr, fmt.Errorf("rolling back %s: %w", tx.root.Name(), rollbackErr))
				}
			}
			// The leader's intent can be installed even if syncing it failed.
			// Record the decision before cleanup removes a peer's intent.
			if finishErr == nil && len(transactions) > 0 && transactions[0].phase == intentFile {
				finishErr = transactions[0].decide(rolledBackFile)
			}
		}
		if finishErr == nil && (!committed || err == nil) {
			finishErr = cleanup(transactions)
		}
		// Look while the destinations are still reserved.
		journals := slices.ContainsFunc(transactions, (*transaction).hasJournal)
		if client != nil {
			finishErr = errors.Join(finishErr, client.Close())
		}
		err = errors.Join(err, finishErr, closeTransactions(transactions))
		live = committed || err == nil
		if journals {
			unfinished := &UnfinishedError{Live: committed, changed: transactions[0].phase == intentFile, path: paths[0], batch: paths, err: err}
			if bucket != nil {
				unfinished.bucket = bucket.BucketName()
			}
			err = unfinished
		} else if committed && err != nil {
			err = fmt.Errorf("the output at %q is live: %w", paths, err)
		}
	}()
	id := rand.Text()
	for _, g := range generations {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		tx, err := begin(g.Path)
		if err != nil {
			return false, locate(err, paths, bucket)
		}
		transactions = append(transactions, tx)
		tx.ID, tx.Leader, tx.Path = id, paths[0], g.Path
		tx.replay = g.Replay
		tx.scratch = *scratch
		if err := tx.prepare(ctx, g, bucket != nil); err != nil {
			return false, fmt.Errorf("preparing %s: %w", g.Path, err)
		}
	}
	// A later renderer may have run while an earlier reservation was lost.
	for _, tx := range transactions {
		if err := tx.guard(); err != nil {
			return false, err
		}
	}
	if bucket != nil {
		client, err = bucket.prepare(ctx, transactions)
		if err != nil {
			return false, err
		}
	}
	if same, err := unchanged(ctx, transactions); err != nil || same {
		return false, err
	}
	for i, tx := range transactions {
		if since := generations[i].Since; since != nil && since.manifest != tx.Old.Files[manifestName] {
			return false, fmt.Errorf("another import changed the output at %s after this one started. Nothing was replaced; run the command again", tx.Path)
		}
	}
	// The first destination owns the only commit decision for the whole batch.
	// Its intent is installed last, before even the first live file changes.
	transactions[0].Paths = paths
	for _, tx := range slices.Backward(transactions) {
		if err := tx.prepareJournal(); err != nil {
			return false, fmt.Errorf("preparing %s: %w", tx.Path, err)
		}
	}
	for _, tx := range transactions {
		if err := tx.checkAddresses(ctx); err != nil {
			return false, fmt.Errorf("comparing addresses in %s: %w", tx.Path, err)
		}
		if tx.replay {
			if err := tx.checkReplayState(ctx); err != nil {
				return false, fmt.Errorf("checking prior state for %s: %w", tx.Path, err)
			}
		}
	}
	for _, tx := range transactions {
		if err := tx.commit(ctx); err != nil {
			return false, fmt.Errorf("publishing %s: %w", tx.root.Name(), err)
		}
	}
	for _, tx := range transactions {
		if tx.Remote != nil {
			if err := tx.Remote.upload(ctx, tx); err != nil {
				return false, fmt.Errorf("publishing remote state for %s: %w", tx.root.Name(), err)
			}
		}
	}
	for _, tx := range transactions {
		if err := tx.guard(); err != nil {
			return false, err
		}
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	err = transactions[0].decide(committedFile)
	committed = transactions[0].phase == committedFile
	return committed, err
}

// checkAddresses refuses to move an object of the previous generation only
// because another one now has, or no longer has, the same name. Both states are
// verified copies in the journal.
func (tx *transaction) checkAddresses(ctx context.Context) error {
	if tx.unchangedState() {
		return nil
	}
	// The names of namesakes are recorded. Other objects cannot be part of such
	// a change, and most imports have none at all.
	namesakes := make(map[string]bool)
	for _, shared := range []map[string]string{tx.Old.Shared, tx.Next.Shared} {
		for address, name := range shared {
			kind, _, _ := strings.Cut(address, ".")
			namesakes[kind+"."+name] = true
		}
	}
	if len(namesakes) == 0 {
		return nil
	}
	// A later destination may have rendered after this one was validated.
	if err := tx.verify(staged+stateName, tx.Next.hash(stateName)); err != nil {
		return err
	}
	old, err := tx.addresses(ctx, backup+stateName, tx.Old.Shared, namesakes)
	if err != nil {
		return err
	}
	next, err := tx.addresses(ctx, staged+stateName, tx.Next.Shared, namesakes)
	if err != nil {
		return err
	}
	var moved [][2]string
	for key, before := range old {
		after := next[key]
		for name, shared := range before {
			if _, kept := after[name]; kept {
				continue
			}
			for renamed, stillShared := range after {
				// Several objects can have one ID, for example the number of a rule.
				// Two different suffixes then mean two different parents.
				if len(before)+len(after) > 2 && name != shared && renamed != stillShared {
					continue
				}
				if _, known := before[renamed]; !known && shared == stillShared {
					moved = append(moved, [2]string{key.kind + "." + name, key.kind + "." + renamed})
				}
			}
		}
	}
	if len(moved) == 0 {
		return nil
	}
	first := slices.MinFunc(moved, func(a, b [2]string) int { return strings.Compare(a[0]+a[1], b[0]+b[1]) })
	return fmt.Errorf("%d addresses would change, for example from %s to %s, because objects with the same name appeared or disappeared. "+
		"Terraform would destroy and create them again with a copy of the old state. Import into an empty directory. "+
		"For each changed address, add a moved block there or run terraform state mv %s %s", len(moved), first[0], first[1], first[0], first[1])
}

type object struct{ kind, id string }

// firstNames maps the address of each separated resource to its first name.
func firstNames(resources []terraformutils.Resource) map[string]string {
	var names map[string]string
	for i := range resources {
		r := &resources[i]
		if r.SharedName == "" {
			continue // Almost all. Do not build their addresses.
		}
		address := r.InstanceInfo.Type + "." + r.ResourceName
		if r.InstanceInfo.Id != address { // Renamed in a saved plan.
			continue
		}
		if names == nil {
			names = make(map[string]string)
		}
		names[address] = r.SharedName
	}
	return names
}

// addresses returns the names of each namesake in a state, with the name that it
// had before Terraformer made it unique. IDs of a type need not be unique.
func (tx *transaction) addresses(ctx context.Context, file string, shared map[string]string, namesakes map[string]bool) (map[object]map[string]string, error) {
	names := make(map[object]map[string]string)
	err := tx.eachObject(ctx, file, func(kind, id, name string) {
		address := kind + "." + name
		first := cmp.Or(shared[address], name)
		if !namesakes[kind+"."+first] {
			return
		}
		key := object{kind, id}
		if names[key] == nil {
			names[key] = make(map[string]string, 1)
		}
		names[key][name] = first
	})
	return names, err
}

func (tx *transaction) eachObject(ctx context.Context, name string, visit func(kind, id, name string)) error {
	f, err := tx.openRegular(name)
	if err != nil {
		return err
	}
	var resource struct {
		Type, Name string
		Instances  []struct{ Attributes struct{ ID json.RawMessage } }
	}
	err = statefile.Walk(ctx, f, nil, func(dec *json.Decoder) error {
		resource.Instances = nil
		if err := dec.Decode(&resource); err != nil {
			return errors.New("invalid Terraform state") // The error could quote a value.
		}
		for _, instance := range resource.Instances {
			if id := string(instance.Attributes.ID); id != "" && id != "null" {
				visit(resource.Type, id, resource.Name)
			}
		}
		return nil
	})
	return errors.Join(err, f.Close())
}

func (tx *transaction) unchangedState() bool {
	return tx.Old.Version == 0 || (tx.Old.Files[stateName] == tx.Next.Files[stateName] && tx.Old.Remote == tx.Next.Remote)
}

// Inspect the verified backup, not a live file that could change during
// preparation. GCS and local state both have a backup for changed generations.
func (tx *transaction) checkReplayState(ctx context.Context) error {
	if tx.unchangedState() {
		return nil
	}
	f, err := tx.openRegular(backup + stateName)
	if err != nil {
		return err
	}
	// Only instance-level metadata matters. Resource attributes can have the
	// same names and must not prevent replacing an otherwise editable state.
	var resource struct {
		Instances []struct {
			Private               string
			Identity              *struct{}
			IdentitySchemaVersion *uint64 `json:"identity_schema_version"`
		}
	}
	err = statefile.Walk(ctx, f, nil, func(dec *json.Decoder) error {
		resource.Instances = resource.Instances[:0]
		if err := dec.Decode(&resource); err != nil {
			return err
		}
		for _, instance := range resource.Instances {
			if instance.Private != "" || instance.Identity != nil || instance.IdentitySchemaVersion != nil {
				return errors.New("plan replay would discard provider-private data or resource identity; use a direct import or a separate destination")
			}
		}
		return nil
	})
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("cannot inspect prior state for provider metadata: %w", err)
	}
	return nil
}

// Skip journaling only for an entire batch. The manifest digest covers ownership,
// counts and remote state too, but it does not prove the live files still match
// their hashes. The bucket has already compared the remote state.
func unchanged(ctx context.Context, transactions []*transaction) (bool, error) {
	for _, tx := range transactions {
		if !maps.Equal(tx.Old.Files, tx.Next.Files) {
			return false, nil
		}
	}
	for _, tx := range transactions {
		for name, hash := range tx.Next.Files {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			info, err := tx.root.Lstat(name)
			if err == nil {
				if !privateOutputMode(info.Mode()) {
					return false, nil // republish to restore private permissions
				}
				err = tx.verify(name, hash)
			}
			if err != nil {
				return false, fmt.Errorf("checking %s: %w", tx.Path, err)
			}
		}
	}
	return true, ctx.Err()
}

// Windows exposes the read-only flag rather than POSIX permission bits.
func privateOutputMode(mode fs.FileMode) bool {
	if runtime.GOOS == "windows" {
		return mode&0o200 != 0
	}
	return mode.Perm() == 0o600
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func generatedName(name string) bool {
	if file, ok := strings.CutPrefix(name, "data/"); ok {
		return validDataName(file)
	}
	return validDataName(name) && (name == stateName || strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json"))
}

func (tx *transaction) prepare(ctx context.Context, g Generation, remote bool) error {
	root := tx.root
	for _, dir := range []string{filepath.Clean(staged), filepath.Clean(backup)} {
		if err := root.Mkdir(dir, 0o700); err != nil {
			return err
		}
		if err := tx.pinDir(dir); err != nil {
			return err
		}
	}
	if err := tx.readOld(g, remote); err != nil {
		return err
	}

	// A generation with no old data files needs no data backup directory
	// or corresponding directory sync.
	if hasData(tx.Old.Files) {
		if err := root.Mkdir(backup+"data", 0o700); err != nil {
			return err
		}
		if err := tx.pinDir(backup + "data"); err != nil {
			return err
		}
	}

	stage := filepath.Join(g.Path, staged)
	var state []byte
	var resources []terraformutils.Resource
	var index stateIndex
	var err error
	if g.RenderResources != nil {
		resources, err = g.RenderResources(stage)
		index.Expected = len(resources)
	} else {
		state, err = g.Render(stage)
	}
	if err != nil {
		return err
	}
	if err := tx.guard(); err != nil {
		return err
	}
	files, err := root.OpenRoot(filepath.Clean(staged))
	if err != nil {
		return err
	}
	defer files.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	sharedNames := firstNames(resources)
	var stateDigest string
	if g.RenderResources != nil {
		stateDigest, err = stageState(ctx, files, resources)
		if g.Staged != nil {
			g.Staged()
		}
		if err == nil {
			err = index.readStream(ctx, files.FS(), stateDigest)
		}
	} else {
		// Validate the same sections as streamed state without rereading the file.
		stateDigest = digest(state)
		if err = writeStaged(files, stateName, state); err == nil {
			err = index.read(ctx, bytes.NewReader(state))
		}
	}
	if err != nil {
		return err
	}
	tx.Next = manifest{Version: 1, Owner: g.Owner, Counts: maps.Clone(g.Counts), Files: make(map[string]string), Shared: sharedNames}
	if err := tx.Next.validate(ctx, files.FS(), &index); err != nil {
		return err
	}
	if remote {
		if _, err := root.Lstat(stateName); !errors.Is(err, fs.ErrNotExist) {
			return errLocalState
		}
		tx.Next.Remote = stateDigest
	} else {
		tx.Next.Files[stateName] = stateDigest
	}
	data, err := json.MarshalIndent(tx.Next, "", "  ")
	if err != nil {
		return err
	}
	if err := writeStaged(files, manifestName, data); err != nil {
		return err
	}
	tx.Next.Files[manifestName] = digest(data)

	if hasData(tx.Next.Files) {
		if err := tx.pinDir(staged + "data"); err != nil {
			return err
		}
	}
	if err := tx.pinData(); err != nil {
		return err
	}
	for name := range tx.Next.Files {
		if _, tracked := tx.Old.Files[name]; !tracked {
			if _, err := root.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
				return unmanagedFile(name)
			}
		}
	}
	return nil
}

// readOld loads the previous generation and refuses to replace another scope or
// a larger one.
func (tx *transaction) readOld(g Generation, remote bool) error {
	old, err := tx.readManifest(manifestName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	tx.Old = old
	if err := tx.Old.checkRecord(remote); err != nil {
		return err
	}
	return CheckReplacement(tx.Old.Owner, g.Owner, tx.Old.Counts, g.Counts)
}

func (tx *transaction) readManifest(name string) (m manifest, err error) {
	f, err := tx.openRegular(name)
	if err != nil {
		return m, err
	}
	data, err := io.ReadAll(f)
	if err := errors.Join(err, f.Close()); err != nil {
		return m, err
	}
	if json.Unmarshal(data, &m) != nil || len(m.Files) == 0 {
		return m, errors.New("invalid output manifest")
	}
	m.Files[manifestName] = digest(data)
	return m, nil
}

// State and the manifest must stay under the reserved root even if a parent
// of the string path passed to Render is redirected.
func stageState(ctx context.Context, files outputRoot, resources []terraformutils.Resource) (string, error) {
	f, err := files.OpenFile(stateName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	err = terraformutils.WriteTfState(ctx, io.MultiWriter(f, h), resources)
	if runtime.GOOS == "windows" {
		err = errors.Join(err, f.Sync())
	}
	return fmt.Sprintf("%x", h.Sum(nil)), errors.Join(err, f.Close())
}

func writeStaged(files outputRoot, name string, data []byte) error {
	f, err := files.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if runtime.GOOS == "windows" {
		err = errors.Join(err, f.Sync())
	}
	return errors.Join(err, f.Close())
}

//go:noinline
func hasData(files map[string]string) bool {
	for name := range files {
		if strings.HasPrefix(name, "data/") {
			return true
		}
	}
	return false
}

func (tx *transaction) copyBackup(name, hash string) error {
	src, err := tx.openRegular(name)
	if err != nil {
		return err
	}
	dst, err := tx.root.OpenFile(backup+name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return errors.Join(err, src.Close())
	}
	if runtime.GOOS == "linux" {
		// Keep the kernel's copy_file_range fast path when available.
		_, err = io.Copy(dst, src)
	} else {
		// File.WriteTo and ReadFrom fall back to a fresh buffer per file.
		_, err = io.CopyBuffer(struct{ io.Writer }{dst}, struct{ io.Reader }{src}, tx.scratch)
	}
	if err := errors.Join(err, src.Close(), dst.Sync(), dst.Close()); err != nil {
		return err
	}
	copied, err := tx.fileDigest(backup + name)
	if err != nil {
		return fmt.Errorf("reading the backup of %s: %w", name, err)
	}
	if copied == hash {
		return nil
	}
	// Almost always, someone edited the file that was copied.
	if err := tx.verify(name, hash); err != nil {
		return err
	}
	return fmt.Errorf("cannot back up %s: the copy differs from the file", name)
}

func (tx *transaction) fileDigest(name string) (string, error) {
	f, err := tx.openRegular(name)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	// os.File.WriteTo would bypass the shared buffer and allocate one per digest.
	_, err = io.CopyBuffer(h, struct{ io.Reader }{f}, tx.scratch)
	if err := errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (tx *transaction) verify(name, hash string) error {
	got, err := tx.fileDigest(name)
	if err != nil {
		return err
	}
	if got != hash {
		return fmt.Errorf("refusing to replace modified file %s", name)
	}
	return nil
}

func (tx *transaction) commit(ctx context.Context) error {
	if err := tx.guard(); err != nil {
		return err
	}
	if hasData(tx.Next.Files) {
		if err := tx.root.Mkdir("data", 0o700); err == nil {
			tx.newData = true
		} else if !errors.Is(err, fs.ErrExist) {
			return err
		}
		if err := tx.pinDir("data"); err != nil {
			return err
		}
	}
	names := slices.Sorted(maps.Keys(tx.Next.Files))
	names = slices.DeleteFunc(names, func(name string) bool { return name == manifestName })
	for name := range tx.Old.Files {
		if _, keep := tx.Next.Files[name]; !keep {
			names = append(names, name)
		}
	}
	for _, name := range append(names, manifestName) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if hash, written := tx.Next.Files[name]; written {
			if err := tx.verify(staged+name, hash); err != nil {
				return err
			}
		}
		var err error
		if hash, exists := tx.Old.Files[name]; exists {
			if err := tx.verify(name, hash); err != nil {
				return err
			}
			if tx.reused[name] {
				info, err := tx.root.Lstat(name)
				if err != nil {
					return err
				}
				if !info.Mode().IsRegular() || !privateOutputMode(info.Mode()) {
					return fmt.Errorf("output permissions changed during publication: %s", name)
				}
				continue
			}
			if _, keep := tx.Next.Files[name]; keep {
				err = tx.root.Rename(staged+name, name)
			} else {
				err = tx.root.Remove(name)
			}
		} else {
			// Link, unlike Rename, cannot overwrite a newly arrived user file.
			err = tx.root.Link(staged+name, name)
		}
		if err != nil {
			return err
		}
		tx.applied = append(tx.applied, name)
	}
	return tx.syncOutput()
}

func (tx *transaction) rollback(ctx context.Context) error {
	var remoteErr error
	if tx.Remote != nil {
		remoteErr = tx.Remote.rollback(ctx, tx)
	}
	return errors.Join(remoteErr, tx.rollbackLocal())
}

func (tx *transaction) rollbackLocal() error {
	if len(tx.applied) == 0 && !tx.newData {
		return nil
	}
	if err := tx.guard(); err != nil {
		return err
	}
	var result error
	for _, name := range slices.Backward(tx.applied) {
		if err := tx.undo(name); err != nil {
			result = errors.Join(result, fmt.Errorf("restoring %s: %w", name, err))
		}
	}
	if tx.newData {
		result = errors.Join(result, tx.root.Remove("data"))
		delete(tx.dirs, "data")
	}
	if len(tx.applied) > 0 {
		result = errors.Join(result, tx.syncOutput())
	}
	return result
}

func (tx *transaction) undo(name string) error {
	old, tracked := tx.Old.Files[name]
	if tracked {
		if err := tx.verify(backup+name, old); err != nil {
			return err
		}
	}
	if hash, written := tx.Next.Files[name]; written {
		if err := tx.verify(name, hash); err != nil {
			return err
		}
		if tracked {
			return tx.root.Rename(backup+name, name)
		}
		if err := tx.checkNewFile(name); err != nil {
			return err
		}
		return tx.root.Remove(name)
	}
	return tx.root.Link(backup+name, name)
}
