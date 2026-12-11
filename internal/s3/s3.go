// Package s3 presigns object URLs and deletes objects in an S3-compatible
// bucket, such as AWS S3, Cloudflare R2 or MinIO. It signs with AWS Signature
// V4 itself rather than pulling in an SDK for two operations.
package s3

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MaxPutSize is the largest object a single PUT may write.
const MaxPutSize = 5 << 30

// Config points at a bucket. Buckets are addressed by path, which every
// compatible service supports.
type Config struct {
	// Endpoint is the service URL, such as https://s3.us-east-1.amazonaws.com.
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
}

// Bucket signs requests for one bucket.
type Bucket struct {
	cfg    Config
	client *http.Client
	now    func() time.Time
}

func New(cfg Config, client *http.Client, now func() time.Time) *Bucket {
	cfg.Endpoint = strings.TrimSuffix(cfg.Endpoint, "/")
	return &Bucket{cfg: cfg, client: client, now: now}
}

func (b *Bucket) objectURL(key string) (*url.URL, error) {
	u, err := url.Parse(b.cfg.Endpoint + "/" + uriEncode(b.cfg.Bucket, false) + "/" + uriEncode(key, true))
	if err != nil {
		return nil, fmt.Errorf("building URL for %s: %w", key, err)
	}
	return u, nil
}

// Presign returns a URL that lets anyone holding it send method to key until
// ttl from now. See https://docs.aws.amazon.com/AmazonS3/latest/API/sigv4-query-string-auth.html.
func (b *Bucket) Presign(method, key string, ttl time.Duration) (string, error) {
	u, err := b.objectURL(key)
	if err != nil {
		return "", err
	}
	b.signQuery(method, u, ttl)
	return u.String(), nil
}

// Delete removes key. A missing key is not an error.
func (b *Bucket) Delete(ctx context.Context, key string) error {
	signed, err := b.Presign(http.MethodDelete, key, time.Minute)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, signed, nil)
	if err != nil {
		return err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("deleting %s: %w", key, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if slices.Contains([]int{http.StatusNoContent, http.StatusOK, http.StatusNotFound}, resp.StatusCode) {
		return nil
	}
	var failure struct{ Code, Message string }
	// The message only adds detail; the status alone is still an error.
	_ = xml.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&failure)
	return fmt.Errorf("deleting %s: s3 %d %s %s", key, resp.StatusCode, failure.Code, failure.Message)
}

// signQuery adds Signature V4 query parameters to u for method, signing only
// the host header, so the URL works with any client.
func (b *Bucket) signQuery(method string, u *url.URL, ttl time.Duration) {
	now := b.now().UTC()
	stamp, day := now.Format("20060102T150405Z"), now.Format("20060102")
	scope := day + "/" + b.cfg.Region + "/s3/aws4_request"
	query := u.Query()
	query.Set("X-Amz-Algorithm", "AWS4-HMAC-SHA256")
	query.Set("X-Amz-Credential", b.cfg.AccessKey+"/"+scope)
	query.Set("X-Amz-Date", stamp)
	query.Set("X-Amz-Expires", strconv.Itoa(int(ttl.Seconds())))
	query.Set("X-Amz-SignedHeaders", "host")
	u.RawQuery = canonicalQuery(query)

	canonical := strings.Join([]string{
		method, u.EscapedPath(), u.RawQuery, "host:" + u.Host + "\n", "host", "UNSIGNED-PAYLOAD",
	}, "\n")
	digest := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(digest[:])
	key := []byte("AWS4" + b.cfg.SecretKey)
	for _, part := range []string{day, b.cfg.Region, "s3", "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	u.RawQuery += "&X-Amz-Signature=" + hex.EncodeToString(hmacSHA256(key, toSign))
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

// uriEncode percent-encodes everything but RFC 3986 unreserved characters
// (and slashes when keepSlash), as Signature V4 requires.
func uriEncode(s string, keepSlash bool) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		switch {
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9',
			c == '-', c == '_', c == '.', c == '~', keepSlash && c == '/':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func canonicalQuery(query url.Values) string {
	pairs := make([]string, 0, len(query))
	for name, values := range query {
		for _, value := range values {
			pairs = append(pairs, uriEncode(name, false)+"="+uriEncode(value, false))
		}
	}
	slices.Sort(pairs)
	return strings.Join(pairs, "&")
}
