// Package archives names actions/cache archives in the bucket and hands out
// short-lived URLs to them, so agents and runners never hold bucket keys.
package archives

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
)

// Bucket is the S3-compatible bucket the archives live in.
type Bucket interface {
	Presign(method, key string, ttl time.Duration) (string, error)
	Delete(ctx context.Context, key string) error
}

// Archives is safe for concurrent use.
type Archives struct {
	bucket  Bucket
	prefix  string
	maxSize int64
}

// New keeps archives under prefix in bucket. maxSize caps one archive.
func New(bucket Bucket, prefix string, maxSize int64) *Archives {
	return &Archives{bucket: bucket, prefix: prefix, maxSize: maxSize}
}

func (a *Archives) key(id int64) string {
	return a.prefix + "archives/" + strconv.FormatInt(id, 10)
}

// MaxSize is the largest archive an upload URL takes.
func (a *Archives) MaxSize() int64 { return a.maxSize }

func (a *Archives) DownloadURL(id int64) (string, error) {
	return a.bucket.Presign(http.MethodGet, a.key(id), protocol.UploadTTL)
}

func (a *Archives) UploadURL(id int64) (string, error) {
	return a.bucket.Presign(http.MethodPut, a.key(id), protocol.UploadTTL)
}

func (a *Archives) Delete(ctx context.Context, id int64) error {
	return a.bucket.Delete(ctx, a.key(id))
}
