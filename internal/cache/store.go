package cache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
)

// Store keeps cache archives and the index. Keys are slash-separated paths
// the server makes up, such as "archives/42". A missing key is fs.ErrNotExist.
type Store interface {
	// Put writes exactly size bytes from body under key, replacing any old value.
	Put(ctx context.Context, key string, body io.Reader, size int64) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// Serve answers r with the value under key, honoring Range. An error
	// after the response started means the body was cut short.
	Serve(w http.ResponseWriter, r *http.Request, key string) error
	// Delete removes key. A missing key is not an error.
	Delete(ctx context.Context, key string) error
}

// Disk is a Store in a local directory.
type Disk struct {
	root string
}

var _ Store = Disk{}

// NewDisk returns a Store rooted at dir, creating it if needed.
func NewDisk(dir string) (Disk, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Disk{}, fmt.Errorf("creating cache directory: %w", err)
	}
	return Disk{root: dir}, nil
}

func (d Disk) path(key string) string {
	return filepath.Join(d.root, filepath.FromSlash(key))
}

// Put writes to a temporary file and renames it, so readers never see a partial value.
func (d Disk) Put(_ context.Context, key string, body io.Reader, size int64) error {
	path := d.path(key)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating directory for %s: %w", key, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".put-*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", key, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // a no-op after the rename
	written, err := io.Copy(tmp, io.LimitReader(body, size))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("writing %s: %w", key, err)
	}
	if written != size {
		return fmt.Errorf("writing %s: got %d of %d bytes", key, written, size)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("writing %s: %w", key, err)
	}
	return nil
}

func (d Disk) Get(_ context.Context, key string) (io.ReadCloser, error) {
	f, err := os.Open(d.path(key))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", key, err)
	}
	return f, nil
}

func (d Disk) Serve(w http.ResponseWriter, r *http.Request, key string) error {
	f, err := os.Open(d.path(key))
	if err != nil {
		return fmt.Errorf("reading %s: %w", key, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("reading %s: %w", key, err)
	}
	http.ServeContent(w, r, "", info.ModTime(), f)
	return nil
}

func (d Disk) Delete(_ context.Context, key string) error {
	if err := os.Remove(d.path(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("deleting %s: %w", key, err)
	}
	return nil
}
