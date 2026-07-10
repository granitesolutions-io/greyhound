package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// tagsRoot is the parallel prefix under which the filesystem backend keeps
// per-object tag sidecars, mirroring how versioning keeps "_versions". It sits
// beside the data tree so it never appears in List results for real keys.
const tagsRoot = "_tags"

// FileStore implements Store using the local filesystem.
type FileStore struct {
	baseDir string
}

// NewFileStore creates a filesystem-backed store rooted at baseDir.
func NewFileStore(baseDir string) *FileStore {
	return &FileStore{baseDir: baseDir}
}

func (f *FileStore) path(key string) string {
	return filepath.Join(f.baseDir, key)
}

func (f *FileStore) Get(key string) ([]byte, error) {
	return os.ReadFile(f.path(key))
}

func (f *FileStore) Put(key string, data []byte) error {
	p := f.path(key)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}

	// Atomic write: tmp + rename
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (f *FileStore) Delete(key string) error {
	// Remove the tag sidecar alongside the object so tags do not outlive it,
	// matching S3, where deleting an object drops its tags. Best-effort.
	_ = os.RemoveAll(f.tagsPath(key))
	return os.RemoveAll(f.path(key))
}

// tagsPath returns the sidecar path holding the tag set for key.
func (f *FileStore) tagsPath(key string) string {
	return filepath.Join(f.baseDir, tagsRoot, key+".json")
}

func (f *FileStore) GetTags(key string) (map[string]string, error) {
	data, err := os.ReadFile(f.tagsPath(key))
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	tags := map[string]string{}
	if err := json.Unmarshal(data, &tags); err != nil {
		return nil, err
	}
	return tags, nil
}

func (f *FileStore) PutTags(key string, tags map[string]string) error {
	p := f.tagsPath(key)

	// An empty tag set clears the sidecar entirely.
	if len(tags) == 0 {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}

	data, err := json.Marshal(tags)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}

	// Atomic write: tmp + rename, matching Put.
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (f *FileStore) Exists(key string) (bool, error) {
	_, err := os.Stat(f.path(key))
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

func (f *FileStore) List(prefix string) ([]string, error) {
	dir := f.path(prefix)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var keys []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		key := prefix + "/" + name
		keys = append(keys, strings.TrimPrefix(key, "/"))
	}
	return keys, nil
}

func (f *FileStore) Stat(key string) (*ItemInfo, error) {
	info, err := os.Stat(f.path(key))
	if err != nil {
		return nil, err
	}
	return &ItemInfo{
		Key:     key,
		Size:    info.Size(),
		ModTime: info.ModTime(),
		IsDir:   info.IsDir(),
	}, nil
}
