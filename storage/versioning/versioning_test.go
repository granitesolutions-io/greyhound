package versioning

import (
	"testing"
	"time"

	"github.com/granitesolutions-io/greyhound/storage"
)

func newTestStore(t *testing.T, opts ...Option) *Store {
	t.Helper()
	return New(storage.NewFileStore(t.TempDir()), opts...)
}

func TestPutRecordsVersionsAndCanonical(t *testing.T) {
	fixed := time.Date(2026, 7, 6, 12, 0, 0, 0, time.UTC)
	s := newTestStore(t, WithClock(func() time.Time { return fixed }))

	if _, err := s.Put("docs/a.md", []byte("v1"), Meta{Author: "joe", Message: "first"}); err != nil {
		t.Fatalf("put v1: %v", err)
	}
	if _, err := s.Put("docs/a.md", []byte("v2"), Meta{Author: "joe", Message: "second"}); err != nil {
		t.Fatalf("put v2: %v", err)
	}

	// Canonical reflects the latest write and is a plain store key.
	got, err := s.Get("docs/a.md")
	if err != nil {
		t.Fatalf("get canonical: %v", err)
	}
	if string(got) != "v2" {
		t.Fatalf("canonical = %q, want v2", got)
	}

	// History is newest-first with correct metadata.
	vers, err := s.List("docs/a.md")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(vers) != 2 {
		t.Fatalf("versions = %d, want 2", len(vers))
	}
	if vers[0].Seq != 2 || vers[1].Seq != 1 {
		t.Fatalf("seqs = %d,%d want 2,1", vers[0].Seq, vers[1].Seq)
	}
	if vers[0].Message != "second" || vers[0].Author != "joe" {
		t.Fatalf("head meta = %+v", vers[0])
	}
	if !vers[0].CreatedAt.Equal(fixed) {
		t.Fatalf("createdAt = %v, want %v", vers[0].CreatedAt, fixed)
	}

	// Each version's bytes are retrievable.
	b1, _ := s.GetVersion("docs/a.md", 1)
	b2, _ := s.GetVersion("docs/a.md", 2)
	if string(b1) != "v1" || string(b2) != "v2" {
		t.Fatalf("version bytes = %q,%q", b1, b2)
	}
}

func TestIdempotentSaveSkipsVersion(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Put("k", []byte("same"), Meta{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put("k", []byte("same"), Meta{}); err != nil {
		t.Fatal(err)
	}
	vers, _ := s.List("k")
	if len(vers) != 1 {
		t.Fatalf("versions = %d, want 1 (identical content should not add a version)", len(vers))
	}
}

func TestRestoreCreatesNewVersion(t *testing.T) {
	s := newTestStore(t)
	s.Put("k", []byte("one"), Meta{})
	s.Put("k", []byte("two"), Meta{})

	v, err := s.Restore("k", 1, Meta{Author: "joe"})
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if v.Seq != 3 {
		t.Fatalf("restored seq = %d, want 3", v.Seq)
	}
	got, _ := s.Get("k")
	if string(got) != "one" {
		t.Fatalf("canonical after restore = %q, want one", got)
	}
	if vers, _ := s.List("k"); len(vers) != 3 {
		t.Fatalf("versions = %d, want 3", len(vers))
	}
}

func TestKeepPrunesOldest(t *testing.T) {
	s := newTestStore(t, WithKeep(2))
	s.Put("k", []byte("a"), Meta{})
	s.Put("k", []byte("b"), Meta{})
	s.Put("k", []byte("c"), Meta{})

	vers, _ := s.List("k")
	if len(vers) != 2 {
		t.Fatalf("versions = %d, want 2", len(vers))
	}
	if vers[0].Seq != 3 || vers[1].Seq != 2 {
		t.Fatalf("kept seqs = %d,%d want 3,2", vers[0].Seq, vers[1].Seq)
	}
	if _, err := s.GetVersion("k", 1); err == nil {
		t.Fatalf("expected pruned version 1 to be gone")
	}
}

func TestDeleteRetainsHistoryByDefault(t *testing.T) {
	s := newTestStore(t)
	s.Put("k", []byte("a"), Meta{})
	if err := s.Delete("k"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := s.Get("k"); err == nil {
		t.Fatalf("expected canonical to be gone after delete")
	}
	if vers, _ := s.List("k"); len(vers) != 1 {
		t.Fatalf("history should be retained, got %d versions", len(vers))
	}
}

func TestPurgeOnDeleteRemovesHistory(t *testing.T) {
	s := newTestStore(t, WithPurgeOnDelete())
	s.Put("k", []byte("a"), Meta{})
	if err := s.Delete("k"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if vers, _ := s.List("k"); len(vers) != 0 {
		t.Fatalf("history should be purged, got %d versions", len(vers))
	}
}
