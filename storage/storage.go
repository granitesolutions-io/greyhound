package storage

import (
	"fmt"
	"os"
	"time"
)

// ItemInfo holds metadata about a storage item.
type ItemInfo struct {
	Key     string
	Size    int64
	ModTime time.Time
	IsDir   bool
}

// Store is the interface for key-value storage backends.
type Store interface {
	Get(key string) ([]byte, error)
	Put(key string, data []byte) error
	Delete(key string) error
	Exists(key string) (bool, error)
	List(prefix string) ([]string, error)
	Stat(key string) (*ItemInfo, error)

	// GetTags returns the tag set attached to an object, or an empty map if
	// the object has no tags. Tags are small key/value metadata stored
	// alongside an object; on S3 they are native object tags, and on the
	// filesystem backend they are kept in a parallel sidecar.
	GetTags(key string) (map[string]string, error)

	// PutTags replaces the entire tag set on an existing object. Passing an
	// empty or nil map clears all tags. AWS constrains native object tags to
	// at most 10 entries with values up to 256 characters, so callers that
	// target S3 must stay within those limits.
	PutTags(key string, tags map[string]string) error
}

// Config holds storage backend configuration.
// If AccessKey and SecretKey are set, S3 is used automatically.
// Otherwise, the filesystem backend is used.
type Config struct {
	// File backend options
	BaseDir string

	// S3 backend options
	Bucket    string
	Prefix    string
	Region    string
	Endpoint  string
	AccessKey string
	SecretKey string
}

// BucketName returns the S3 bucket name for the given service.
// Resolution order:
//  1. S3_BUCKET env var (full override)
//  2. {S3_PREFIX}-{env}-{service}  (S3_PREFIX defaults to "granitesolutions")
//
// If env is empty, falls back to ENVIRONMENT env var, then "dev".
func BucketName(env, service string) string {
	if bucket := os.Getenv("S3_BUCKET"); bucket != "" {
		return bucket
	}
	prefix := os.Getenv("S3_PREFIX")
	if prefix == "" {
		prefix = "granitesolutions"
	}
	if env == "" {
		env = os.Getenv("ENVIRONMENT")
	}
	if env == "" {
		env = "dev"
	}
	return prefix + "-" + env + "-" + service
}

// New creates a Store from the given configuration.
// If AccessKey and SecretKey are provided, an S3 store is created.
// Otherwise, a filesystem store is created using BaseDir.
func New(cfg Config) (Store, error) {
	if cfg.AccessKey != "" && cfg.SecretKey != "" {
		if cfg.Bucket == "" {
			return nil, fmt.Errorf("storage: bucket is required for s3 backend")
		}
		return NewS3Store(cfg)
	}

	if cfg.BaseDir == "" {
		return nil, fmt.Errorf("storage: base directory is required for file backend")
	}
	return NewFileStore(cfg.BaseDir), nil
}
