// Package versioning layers an immutable revision history on top of any
// storage.Store, without changing how current values are stored.
//
// A versioned write keeps the canonical object exactly where a plain
// store.Put would place it — so existing readers are unaffected — and
// additionally records an immutable snapshot plus a manifest under a
// separate history root (default "_versions"). Because it uses only the
// Store interface (Get/Put/Delete/Exists), it works identically on the
// filesystem and S3 backends, and any service can opt in per write path.
//
// Storage layout for a versioned key "library/policies/pet.md":
//
//	library/policies/pet.md                        canonical current value
//	_versions/library/policies/pet.md/index.json   ordered manifest
//	_versions/library/policies/pet.md/000001       immutable snapshots
//	_versions/library/policies/pet.md/000002
//
// Versioning is opt-in and additive: services that keep calling the
// underlying store.Put directly are entirely unaffected.
package versioning

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/granitesolutions-io/greyhound/storage"
)

const defaultRoot = "_versions"

// Meta is caller-supplied context recorded with each version.
type Meta struct {
	Author  string
	Message string
}

// Version describes one stored revision of a key.
type Version struct {
	Seq       int       `json:"seq"`
	Size      int64     `json:"size"`
	Hash      string    `json:"hash"` // sha256 hex of the content
	Author    string    `json:"author,omitempty"`
	Message   string    `json:"message,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// manifest is the persisted history for a key, ascending by Seq.
type manifest struct {
	Versions []Version `json:"versions"`
}

// Store wraps a storage.Store, recording a revision history alongside the
// canonical object on every Put. It is safe for concurrent use within a
// single process; see the package notes on cross-process writes.
type Store struct {
	inner storage.Store
	root  string
	keep  int
	purge bool
	now   func() time.Time

	mu sync.Mutex
}

// Option configures a Store.
type Option func(*Store)

// WithRoot sets the history prefix (default "_versions").
func WithRoot(root string) Option {
	return func(s *Store) {
		if root != "" {
			s.root = root
		}
	}
}

// WithKeep caps retained versions per key; older snapshots are pruned on
// write. Zero (the default) keeps every version.
func WithKeep(n int) Option { return func(s *Store) { s.keep = n } }

// WithPurgeOnDelete also removes a key's history when Delete is called. By
// default history is retained so deletes remain recoverable.
func WithPurgeOnDelete() Option { return func(s *Store) { s.purge = true } }

// WithClock overrides the timestamp source (primarily for tests).
func WithClock(fn func() time.Time) Option {
	return func(s *Store) {
		if fn != nil {
			s.now = fn
		}
	}
}

// New wraps inner with versioning.
func New(inner storage.Store, opts ...Option) *Store {
	s := &Store{
		inner: inner,
		root:  defaultRoot,
		now:   func() time.Time { return time.Now().UTC() },
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

func (s *Store) dirKey(key string) string      { return s.root + "/" + key }
func (s *Store) manifestKey(key string) string { return s.dirKey(key) + "/index.json" }
func (s *Store) blobKey(key string, seq int) string {
	return fmt.Sprintf("%s/%06d", s.dirKey(key), seq)
}

// Get returns the current canonical value (passthrough to the inner store).
func (s *Store) Get(key string) ([]byte, error) { return s.inner.Get(key) }

// Put writes data to the canonical key and appends an immutable version.
// If data is byte-identical to the current head version, the canonical value
// is refreshed but no new version is recorded, so idempotent saves do not
// churn the history.
func (s *Store) Put(key string, data []byte, m Meta) (Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	man, err := s.readManifest(key)
	if err != nil {
		return Version{}, err
	}

	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	// Idempotent save: identical to head → refresh canonical, no new version.
	if n := len(man.Versions); n > 0 && man.Versions[n-1].Hash == hash {
		if err := s.inner.Put(key, data); err != nil {
			return Version{}, fmt.Errorf("versioning: put canonical %q: %w", key, err)
		}
		return man.Versions[n-1], nil
	}

	seq := 1
	if n := len(man.Versions); n > 0 {
		seq = man.Versions[n-1].Seq + 1
	}

	// Write the immutable snapshot first, then the canonical value, so the
	// manifest (written last) only ever references committed data. A crash
	// between steps leaves at worst an orphan blob, which the next write at
	// this seq overwrites.
	if err := s.inner.Put(s.blobKey(key, seq), data); err != nil {
		return Version{}, fmt.Errorf("versioning: put snapshot %q#%d: %w", key, seq, err)
	}
	if err := s.inner.Put(key, data); err != nil {
		return Version{}, fmt.Errorf("versioning: put canonical %q: %w", key, err)
	}

	v := Version{
		Seq:       seq,
		Size:      int64(len(data)),
		Hash:      hash,
		Author:    m.Author,
		Message:   m.Message,
		CreatedAt: s.now(),
	}
	man.Versions = append(man.Versions, v)
	s.prune(key, &man)

	if err := s.writeManifest(key, man); err != nil {
		return Version{}, err
	}
	return v, nil
}

// prune enforces the keep limit by deleting the oldest snapshots.
func (s *Store) prune(key string, man *manifest) {
	if s.keep <= 0 || len(man.Versions) <= s.keep {
		return
	}
	drop := len(man.Versions) - s.keep
	for _, v := range man.Versions[:drop] {
		// Best-effort: a failed blob delete leaves a harmless orphan.
		_ = s.inner.Delete(s.blobKey(key, v.Seq))
	}
	man.Versions = append([]Version(nil), man.Versions[drop:]...)
}

// List returns the version history for key, newest first. A key with no
// history yields an empty slice and a nil error.
func (s *Store) List(key string) ([]Version, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	man, err := s.readManifest(key)
	if err != nil {
		return nil, err
	}
	n := len(man.Versions)
	out := make([]Version, n)
	for i, v := range man.Versions {
		out[n-1-i] = v
	}
	return out, nil
}

// GetVersion returns the stored bytes of a specific revision.
func (s *Store) GetVersion(key string, seq int) ([]byte, error) {
	return s.inner.Get(s.blobKey(key, seq))
}

// Restore writes an earlier revision's bytes back to the canonical key as a
// new version. It is non-destructive: prior versions (including the one being
// restored) are retained.
func (s *Store) Restore(key string, seq int, m Meta) (Version, error) {
	data, err := s.GetVersion(key, seq)
	if err != nil {
		return Version{}, fmt.Errorf("versioning: restore %q#%d: %w", key, seq, err)
	}
	if m.Message == "" {
		m.Message = fmt.Sprintf("restore version %d", seq)
	}
	return s.Put(key, data, m)
}

// Delete removes the canonical object. History is retained unless the Store
// was created WithPurgeOnDelete.
func (s *Store) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.inner.Delete(key); err != nil {
		return err
	}
	if s.purge {
		return s.inner.Delete(s.dirKey(key))
	}
	return nil
}

func (s *Store) readManifest(key string) (manifest, error) {
	var man manifest
	mk := s.manifestKey(key)

	// Distinguish "no history yet" from a real backend error so a transient
	// failure never silently discards existing history.
	ok, err := s.inner.Exists(mk)
	if err != nil {
		return man, fmt.Errorf("versioning: stat manifest %q: %w", key, err)
	}
	if !ok {
		return man, nil
	}

	data, err := s.inner.Get(mk)
	if err != nil {
		return man, fmt.Errorf("versioning: read manifest %q: %w", key, err)
	}
	if len(data) == 0 {
		return man, nil
	}
	if err := json.Unmarshal(data, &man); err != nil {
		return man, fmt.Errorf("versioning: corrupt manifest %q: %w", key, err)
	}
	return man, nil
}

func (s *Store) writeManifest(key string, man manifest) error {
	data, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		return fmt.Errorf("versioning: marshal manifest %q: %w", key, err)
	}
	if err := s.inner.Put(s.manifestKey(key), data); err != nil {
		return fmt.Errorf("versioning: write manifest %q: %w", key, err)
	}
	return nil
}
