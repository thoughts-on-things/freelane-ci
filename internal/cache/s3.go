package cache

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Parts of at least 64 MiB keep a 10,000-part upload above any archive size
// GitHub allows, while most archives fit in a single PUT.
const defaultPartSize = 64 << 20

// S3Config points at a bucket on S3 or a compatible service such as R2 or MinIO.
type S3Config struct {
	// Endpoint is the service URL, for example https://s3.us-east-1.amazonaws.com.
	// Buckets are addressed by path, which every compatible service supports.
	Endpoint  string
	Region    string
	Bucket    string
	Prefix    string
	AccessKey string
	SecretKey string
}

// S3 is a Store in an S3 bucket. It signs requests with AWS Signature V4
// itself rather than pulling in an SDK for five calls.
type S3 struct {
	cfg      S3Config
	client   *http.Client
	now      func() time.Time
	partSize int64
}

var _ Store = (*S3)(nil)

// NewS3 returns a Store that sends signed requests through client.
func NewS3(client *http.Client, cfg S3Config, now func() time.Time) *S3 {
	cfg.Endpoint = strings.TrimSuffix(cfg.Endpoint, "/")
	return &S3{cfg: cfg, client: client, now: now, partSize: defaultPartSize}
}

// Put sends small values in one request and larger ones as a multipart upload.
func (s *S3) Put(ctx context.Context, key string, body io.Reader, size int64) error {
	if size <= s.partSize {
		resp, err := s.send(ctx, http.MethodPut, key, nil, nil, body, size)
		if err != nil {
			return fmt.Errorf("writing %s: %w", key, err)
		}
		return closeChecked(resp, "writing "+key, http.StatusOK)
	}
	if err := s.putMultipart(ctx, key, body, size); err != nil {
		return fmt.Errorf("writing %s: %w", key, err)
	}
	return nil
}

func (s *S3) putMultipart(ctx context.Context, key string, body io.Reader, size int64) error {
	resp, err := s.send(ctx, http.MethodPost, key, url.Values{"uploads": {""}}, nil, nil, 0)
	if err != nil {
		return err
	}
	var initiated struct {
		UploadID string `xml:"UploadId"`
	}
	if err := decodeXML(resp, &initiated); err != nil {
		return fmt.Errorf("starting multipart upload: %w", err)
	}
	upload := url.Values{"uploadId": {initiated.UploadID}}

	type part struct {
		PartNumber int
		ETag       string
	}
	var parts []part
	for number, remaining := 1, size; remaining > 0; number++ {
		n := min(s.partSize, remaining)
		query := url.Values{"uploadId": {initiated.UploadID}, "partNumber": {strconv.Itoa(number)}}
		resp, err := s.send(ctx, http.MethodPut, key, query, nil, io.LimitReader(body, n), n)
		if err == nil {
			parts = append(parts, part{number, resp.Header.Get("ETag")})
			err = closeChecked(resp, fmt.Sprintf("uploading part %d", number), http.StatusOK)
		}
		if err != nil {
			return errors.Join(err, s.abort(ctx, key, upload))
		}
		remaining -= n
	}

	complete, err := xml.Marshal(struct {
		XMLName xml.Name `xml:"CompleteMultipartUpload"`
		Parts   []part   `xml:"Part"`
	}{Parts: parts})
	if err != nil {
		return errors.Join(err, s.abort(ctx, key, upload))
	}
	resp, err = s.send(ctx, http.MethodPost, key, upload, nil, bytes.NewReader(complete), int64(len(complete)))
	if err == nil {
		// S3 can answer 200 and still report a failure in the body.
		var result struct {
			XMLName xml.Name
			Code    string
			Message string
		}
		err = decodeXML(resp, &result)
		if err == nil && result.XMLName.Local == "Error" {
			err = fmt.Errorf("%s: %s", result.Code, result.Message)
		}
	}
	if err != nil {
		return errors.Join(fmt.Errorf("completing multipart upload: %w", err), s.abort(ctx, key, upload))
	}
	return nil
}

// abort frees the parts of a failed upload, even when ctx was canceled.
func (s *S3) abort(ctx context.Context, key string, upload url.Values) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	resp, err := s.send(ctx, http.MethodDelete, key, upload, nil, nil, 0)
	if err != nil {
		return fmt.Errorf("aborting multipart upload: %w", err)
	}
	return closeChecked(resp, "aborting multipart upload", http.StatusNoContent, http.StatusOK, http.StatusNotFound)
}

func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	resp, err := s.send(ctx, http.MethodGet, key, nil, nil, nil, 0)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", key, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, closeChecked(resp, "reading "+key, http.StatusOK)
	}
	return resp.Body, nil
}

// servedHeaders are the response headers Serve passes from S3 to the client.
var servedHeaders = []string{"Accept-Ranges", "Content-Length", "Content-Range", "Content-Type", "ETag", "Last-Modified"}

// Serve forwards the client's Range to S3 and streams the answer back, so
// clients never need credentials or a route to the bucket.
func (s *S3) Serve(w http.ResponseWriter, r *http.Request, key string) error {
	header := http.Header{}
	if rng := r.Header.Get("Range"); rng != "" {
		header.Set("Range", rng)
	}
	resp, err := s.send(r.Context(), r.Method, key, nil, header, nil, 0)
	if err != nil {
		return fmt.Errorf("reading %s: %w", key, err)
	}
	if !slices.Contains([]int{http.StatusOK, http.StatusPartialContent, http.StatusRequestedRangeNotSatisfiable}, resp.StatusCode) {
		return closeChecked(resp, "reading "+key, http.StatusOK)
	}
	defer func() { _ = resp.Body.Close() }()
	for _, name := range servedHeaders {
		if value := resp.Header.Get(name); value != "" {
			w.Header().Set(name, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		return fmt.Errorf("streaming %s: %w", key, err)
	}
	return nil
}

func (s *S3) Delete(ctx context.Context, key string) error {
	resp, err := s.send(ctx, http.MethodDelete, key, nil, nil, nil, 0)
	if err != nil {
		return fmt.Errorf("deleting %s: %w", key, err)
	}
	return closeChecked(resp, "deleting "+key, http.StatusNoContent, http.StatusOK, http.StatusNotFound)
}

// send signs and sends one request for key. body may be nil when size is 0.
func (s *S3) send(ctx context.Context, method, key string, query url.Values, header http.Header, body io.Reader, size int64) (*http.Response, error) {
	target := s.cfg.Endpoint + "/" + uriEncode(s.cfg.Bucket, false) + "/" + uriEncode(s.cfg.Prefix+key, true)
	if len(query) > 0 {
		target += "?" + canonicalQuery(query)
	}
	if body == nil {
		body = http.NoBody
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = size
	for name, values := range header {
		req.Header[name] = values
	}
	// Bodies are streamed, so they can't be hashed up front.
	s.sign(req, "UNSIGNED-PAYLOAD")
	return s.client.Do(req)
}

// sign adds AWS Signature V4 headers covering the host and every header already set.
// See https://docs.aws.amazon.com/AmazonS3/latest/API/sig-v4-header-based-auth.html.
func (s *S3) sign(req *http.Request, payloadHash string) {
	now := s.now().UTC()
	stamp, day := now.Format("20060102T150405Z"), now.Format("20060102")
	req.Header.Set("X-Amz-Date", stamp)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	headers := map[string]string{"host": req.URL.Host}
	for name, values := range req.Header {
		headers[strings.ToLower(name)] = strings.TrimSpace(strings.Join(values, ","))
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	slices.Sort(names)
	var canonicalHeaders strings.Builder
	for _, name := range names {
		canonicalHeaders.WriteString(name + ":" + headers[name] + "\n")
	}
	signedHeaders := strings.Join(names, ";")

	canonical := strings.Join([]string{
		req.Method, req.URL.EscapedPath(), req.URL.RawQuery, canonicalHeaders.String(), signedHeaders, payloadHash,
	}, "\n")
	scope := day + "/" + s.cfg.Region + "/s3/aws4_request"
	digest := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(digest[:])

	key := []byte("AWS4" + s.cfg.SecretKey)
	for _, part := range []string{day, s.cfg.Region, "s3", "aws4_request"} {
		key = hmacSHA256(key, part)
	}
	signature := hex.EncodeToString(hmacSHA256(key, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+s.cfg.AccessKey+"/"+scope+
		",SignedHeaders="+signedHeaders+",Signature="+signature)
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

// closeChecked closes resp and turns a status outside ok into an error with S3's
// message. A 404 wraps fs.ErrNotExist.
func closeChecked(resp *http.Response, doing string, ok ...int) error {
	defer func() { _ = resp.Body.Close() }()
	if slices.Contains(ok, resp.StatusCode) {
		return nil
	}
	var failure struct{ Code, Message string }
	// The message only adds detail; the status alone is still an error.
	_ = xml.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&failure)
	err := fmt.Errorf("%s: s3 %d %s %s", doing, resp.StatusCode, failure.Code, failure.Message)
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: %w", err, fs.ErrNotExist)
	}
	return err
}

// decodeXML checks for a 200, then decodes and closes the body.
func decodeXML(resp *http.Response, into any) error {
	if resp.StatusCode != http.StatusOK {
		return closeChecked(resp, "s3 request", http.StatusOK)
	}
	defer func() { _ = resp.Body.Close() }()
	return xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(into)
}
