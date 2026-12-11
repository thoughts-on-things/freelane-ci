package archives

import (
	"context"
	"testing"
	"time"
)

type fakeBucket struct{ deleted []string }

func (f *fakeBucket) Presign(method, key string, ttl time.Duration) (string, error) {
	return method + " " + key + " " + ttl.String(), nil
}

func (f *fakeBucket) Delete(_ context.Context, key string) error {
	f.deleted = append(f.deleted, key)
	return nil
}

func TestArchivesLiveUnderThePrefix(t *testing.T) {
	bucket := &fakeBucket{}
	a := New(bucket, "freelane/", 10)
	if got, _ := a.UploadURL(7); got != "PUT freelane/archives/7 6h0m0s" {
		t.Fatalf("UploadURL = %q", got)
	}
	if got, _ := a.DownloadURL(7); got != "GET freelane/archives/7 6h0m0s" {
		t.Fatalf("DownloadURL = %q", got)
	}
	if err := a.Delete(t.Context(), 7); err != nil || bucket.deleted[0] != "freelane/archives/7" {
		t.Fatalf("Delete = %v, deleted %v", err, bucket.deleted)
	}
	if a.MaxSize() != 10 {
		t.Fatalf("MaxSize = %d", a.MaxSize())
	}
}
