package s3

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestPresignMatchesAWSExample checks the signature against the worked example in
// https://docs.aws.amazon.com/AmazonS3/latest/API/sigv4-query-string-auth.html.
func TestPresignMatchesAWSExample(t *testing.T) {
	b := New(Config{Region: "us-east-1", AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"},
		http.DefaultClient, func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) })
	u, err := url.Parse("https://examplebucket.s3.amazonaws.com/test.txt")
	if err != nil {
		t.Fatal(err)
	}
	b.signQuery(http.MethodGet, u, 24*time.Hour)
	const want = "aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if got := u.Query().Get("X-Amz-Signature"); got != want {
		t.Fatalf("signature = %s, want %s", got, want)
	}
}

func TestPresignAddressesTheBucketByPath(t *testing.T) {
	b := New(Config{Endpoint: "https://r2.example.com/", Region: "auto", Bucket: "ci-cache", AccessKey: "a", SecretKey: "s"}, http.DefaultClient, time.Now)
	signed, err := b.Presign(http.MethodPut, "freelane/archives/12 a", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(signed, "https://r2.example.com/ci-cache/freelane/archives/12%20a?") || !strings.Contains(signed, "X-Amz-Expires=3600") {
		t.Fatalf("presigned URL = %s", signed)
	}
}

func TestDelete(t *testing.T) {
	var method, path string
	status := http.StatusNoContent
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		w.WriteHeader(status)
		_, _ = w.Write([]byte("<Error><Code>AccessDenied</Code><Message>no</Message></Error>"))
	}))
	defer server.Close()
	b := New(Config{Endpoint: server.URL, Region: "auto", Bucket: "b", AccessKey: "a", SecretKey: "s"}, server.Client(), time.Now)

	if err := b.Delete(t.Context(), "archives/1"); err != nil || method != http.MethodDelete || path != "/b/archives/1" {
		t.Fatalf("Delete = %v (%s %s)", err, method, path)
	}
	status = http.StatusNotFound
	if err := b.Delete(t.Context(), "archives/1"); err != nil {
		t.Fatalf("deleting a missing key: %v", err)
	}
	status = http.StatusForbidden
	if err := b.Delete(t.Context(), "archives/1"); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("err = %v, want S3's error code", err)
	}
}
