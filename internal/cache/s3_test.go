package cache

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// The example from https://docs.aws.amazon.com/AmazonS3/latest/API/sig-v4-header-based-auth.html
// ("GET Object"), which pins the whole canonical request and key derivation.
func TestSignMatchesAWSExample(t *testing.T) {
	s := NewS3(nil, S3Config{
		Region:    "us-east-1",
		AccessKey: "AKIAIOSFODNN7EXAMPLE",
		SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
	}, func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) })
	req, _ := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	s.sign(req, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request," +
		"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date," +
		"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("Authorization =\n%s\nwant\n%s", got, want)
	}
}

// fakeS3 keeps objects in memory and speaks just enough of the API, including
// multipart uploads. Every request must be signed for its bucket.
type fakeS3 struct {
	mu        sync.Mutex
	objects   map[string][]byte
	parts     map[string]map[int][]byte
	uploads   int
	aborted   int
	failParts bool
}

var partPath = regexp.MustCompile(`^/bucket/(.+)$`)

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=key/") {
		http.Error(w, "<Error><Code>AccessDenied</Code></Error>", http.StatusForbidden)
		return
	}
	match := partPath.FindStringSubmatch(r.URL.EscapedPath())
	if match == nil {
		http.Error(w, "<Error><Code>NoSuchBucket</Code></Error>", http.StatusNotFound)
		return
	}
	key, query := match[1], r.URL.Query()
	body, _ := io.ReadAll(r.Body)
	switch {
	case r.Method == http.MethodPost && query.Has("uploads"):
		f.uploads++
		id := fmt.Sprint(f.uploads)
		f.parts[id] = map[int][]byte{}
		_, _ = fmt.Fprintf(w, "<InitiateMultipartUploadResult><UploadId>%s</UploadId></InitiateMultipartUploadResult>", id)
	case r.Method == http.MethodPut && query.Has("partNumber"):
		if f.failParts {
			http.Error(w, "<Error><Code>SlowDown</Code></Error>", http.StatusServiceUnavailable)
			return
		}
		var n int
		_, _ = fmt.Sscan(query.Get("partNumber"), &n)
		f.parts[query.Get("uploadId")][n] = body
		w.Header().Set("ETag", fmt.Sprintf(`"etag-%d"`, n))
	case r.Method == http.MethodPost && query.Has("uploadId"):
		parts := f.parts[query.Get("uploadId")]
		numbers := make([]int, 0, len(parts))
		for n := range parts {
			numbers = append(numbers, n)
		}
		sort.Ints(numbers)
		var joined []byte
		for _, n := range numbers {
			if !bytes.Contains(body, fmt.Appendf(nil, "<PartNumber>%d</PartNumber><ETag>&#34;etag-%d&#34;</ETag>", n, n)) {
				_, _ = io.WriteString(w, "<Error><Code>InvalidPart</Code></Error>")
				return
			}
			joined = append(joined, parts[n]...)
		}
		f.objects[key] = joined
		_, _ = io.WriteString(w, "<CompleteMultipartUploadResult/>")
	case r.Method == http.MethodDelete && query.Has("uploadId"):
		f.aborted++
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPut:
		f.objects[key] = body
	case r.Method == http.MethodGet:
		object, ok := f.objects[key]
		if !ok {
			http.Error(w, "<Error><Code>NoSuchKey</Code></Error>", http.StatusNotFound)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(object))
	case r.Method == http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	}
}

func newFakeS3(t *testing.T) (*S3, *fakeS3) {
	t.Helper()
	fake := &fakeS3{objects: map[string][]byte{}, parts: map[string]map[int][]byte{}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	store := NewS3(server.Client(), S3Config{
		Endpoint: server.URL + "/", Region: "auto", Bucket: "bucket", Prefix: "my-org/pool/",
		AccessKey: "key", SecretKey: "secret",
	}, time.Now)
	store.partSize = 4
	return store, fake
}

func TestS3PutGetDelete(t *testing.T) {
	store, fake := newFakeS3(t)
	ctx := t.Context()
	if err := store.Put(ctx, "index.json", strings.NewReader("{}"), 2); err != nil {
		t.Fatal(err)
	}
	if string(fake.objects["my-org/pool/index.json"]) != "{}" {
		t.Fatalf("objects = %v, want the key under the prefix", fake.objects)
	}
	body, err := store.Get(ctx, "index.json")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(body)
	_ = body.Close()
	if string(got) != "{}" {
		t.Fatalf("get = %q", got)
	}
	if err := store.Delete(ctx, "index.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, "index.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("get after delete = %v, want fs.ErrNotExist", err)
	}
	if err := store.Delete(ctx, "index.json"); err != nil {
		t.Fatalf("deleting a missing key = %v, want nil", err)
	}
}

func TestS3PutsLargeValuesInParts(t *testing.T) {
	store, fake := newFakeS3(t)
	if err := store.Put(t.Context(), "archives/1", strings.NewReader("0123456789"), 10); err != nil {
		t.Fatal(err)
	}
	if got := string(fake.objects["my-org/pool/archives/1"]); got != "0123456789" {
		t.Fatalf("object = %q", got)
	}
	if len(fake.parts["1"]) != 3 {
		t.Fatalf("parts = %d, want 3 of at most 4 bytes", len(fake.parts["1"]))
	}
}

func TestS3AbortsAFailedMultipartUpload(t *testing.T) {
	store, fake := newFakeS3(t)
	fake.failParts = true
	err := store.Put(t.Context(), "archives/1", strings.NewReader("0123456789"), 10)
	if err == nil || !strings.Contains(err.Error(), "SlowDown") {
		t.Fatalf("err = %v, want S3's error", err)
	}
	if fake.aborted != 1 {
		t.Fatalf("aborted = %d, want 1", fake.aborted)
	}
}

func TestS3ServeForwardsRange(t *testing.T) {
	store, fake := newFakeS3(t)
	fake.objects["my-org/pool/archives/1"] = []byte("0123456789")
	req := httptest.NewRequest(http.MethodGet, "/download/1", nil)
	req.Header.Set("Range", "bytes=3-5")
	rec := httptest.NewRecorder()
	if err := store.Serve(rec, req, "archives/1"); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "345" || rec.Header().Get("Content-Range") != "bytes 3-5/10" {
		t.Fatalf("serve = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	missing := store.Serve(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/download/2", nil), "archives/2")
	if !errors.Is(missing, fs.ErrNotExist) {
		t.Fatalf("missing = %v, want fs.ErrNotExist", missing)
	}
}

func TestS3ReportsServiceErrors(t *testing.T) {
	store, _ := newFakeS3(t)
	store.cfg.AccessKey = "wrong"
	err := store.Put(t.Context(), "index.json", strings.NewReader("{}"), 2)
	if err == nil || !strings.Contains(err.Error(), "403 AccessDenied") {
		t.Fatalf("err = %v, want the status and S3 code", err)
	}
}
