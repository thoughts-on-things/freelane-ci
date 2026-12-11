// Package cache serves the GitHub Actions cache protocol (v2) to the runners
// on one node, so actions/cache and the setup-* actions save to and restore
// from the fleet's own bucket instead of GitHub's cloud.
//
// Jobs reach it through ACTIONS_RESULTS_URL. Cache calls are answered here,
// with the control plane keeping the index; every other results call, such as
// artifact uploads, goes on to GitHub. Archives upload to this proxy through
// the subset of the Azure Blob protocol the actions toolkit speaks, which it
// then PUTs to a presigned bucket URL, so the node holds no bucket keys.
// Downloads go straight from the bucket.
package cache

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
)

const (
	cacheService = "github.actions.results.api.v1.CacheService"
	// Limits from the actions toolkit's own validation.
	maxKeyLength     = 512
	maxRestoreKeys   = 10
	maxRequestBody   = 1 << 20
	maxBlockIDLength = 64
	maxBlocks        = 50_000 // Azure's limit per blob
	// maxBlockSize caps one staged block. The toolkit uploads in chunks of
	// 64 MiB or less.
	maxBlockSize   = 256 << 20
	defaultJobWait = 30 * time.Second
	defaultRetry   = time.Second
)

// Index is the control plane's cache index. The agent's AgentService client
// implements it.
type Index interface {
	LookupCache(context.Context, *connect.Request[freelanev1.LookupCacheRequest]) (*connect.Response[freelanev1.LookupCacheResponse], error)
	ReserveCache(context.Context, *connect.Request[freelanev1.ReserveCacheRequest]) (*connect.Response[freelanev1.ReserveCacheResponse], error)
	CommitCache(context.Context, *connect.Request[freelanev1.CommitCacheRequest]) (*connect.Response[freelanev1.CommitCacheResponse], error)
}

// Config sets up a Server.
type Config struct {
	Index   Index
	Runners *Runners
	// Upstream is GitHub's results service, where non-cache calls go and
	// runtime tokens are verified.
	Upstream *url.URL
	// Client reaches Upstream and the bucket.
	Client *http.Client
	// Staging holds uploaded blocks until their archive is committed.
	Staging string
	// JobWait is how long a call waits for the control plane to learn the
	// runner's job, which GitHub reports moments after the job starts.
	// Defaults to 30s.
	JobWait time.Duration
	// RetryEvery spaces those attempts. Defaults to 1s.
	RetryEvery time.Duration
	Now        func() time.Time
	Logger     *slog.Logger
}

// Server is an http.Handler for runners.
type Server struct {
	cfg    Config
	verify *verifier
	proxy  *httputil.ReverseProxy
	secret []byte

	mu      sync.Mutex
	uploads map[int64]*upload
}

// upload is an archive between CreateCacheEntry and FinalizeCacheEntryUpload.
type upload struct {
	id      int64
	runner  string
	scope   string
	key     string
	version string
	target  string // presigned bucket URL
	maxSize int64
	dir     string
	created time.Time
	// blocks maps staged block IDs to their sizes; staged is their sum,
	// which never passes maxSize.
	blocks map[string]int64
	staged int64
	size   int64
	stored bool
	// busy is set while the archive is written to the bucket.
	busy bool
}

// New returns a Server and clears blocks left from a previous run.
func New(cfg Config) (*Server, error) {
	if cfg.JobWait == 0 {
		cfg.JobWait = defaultJobWait
	}
	if cfg.RetryEvery == 0 {
		cfg.RetryEvery = defaultRetry
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if err := os.RemoveAll(cfg.Staging); err != nil {
		return nil, fmt.Errorf("clearing cache staging directory: %w", err)
	}
	if err := os.MkdirAll(cfg.Staging, 0o700); err != nil {
		return nil, fmt.Errorf("creating cache staging directory: %w", err)
	}

	s := &Server{
		cfg:     cfg,
		verify:  newVerifier(cfg.Upstream, cfg.Client, cfg.Now),
		secret:  make([]byte, 32),
		uploads: map[int64]*upload{},
	}
	_, _ = rand.Read(s.secret) // never fails
	s.proxy = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(cfg.Upstream)
			r.Out.Host = cfg.Upstream.Host
		},
		Transport: cfg.Client.Transport,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			cfg.Logger.Error("forwarding to GitHub", "path", r.URL.Path, "error", err)
			twirpError(w, http.StatusBadGateway, "unavailable", "GitHub's results service is unreachable")
		},
	}
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && path == "/twirp/"+cacheService+"/CreateCacheEntry":
		s.createEntry(w, r)
	case r.Method == http.MethodPost && path == "/twirp/"+cacheService+"/FinalizeCacheEntryUpload":
		s.finalizeEntry(w, r)
	case r.Method == http.MethodPost && path == "/twirp/"+cacheService+"/GetCacheEntryDownloadURL":
		s.downloadURL(w, r)
	case strings.HasPrefix(path, "/twirp/"+cacheService+"/"):
		twirpError(w, http.StatusNotFound, "bad_route", "this cache does not serve "+path)
	case strings.HasPrefix(path, "/twirp/"):
		s.forward(w, r)
	case r.Method == http.MethodPut && strings.HasPrefix(path, "/upload/"):
		s.receiveArchive(w, r)
	default:
		http.NotFound(w, r)
	}
}

// Run sweeps every minute until ctx ends.
func (s *Server) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.Sweep(); err != nil {
				s.cfg.Logger.Error("sweeping cache uploads", "error", err)
			}
		}
	}
}

// Sweep drops uploads whose job never finalized them. The control plane
// expires their reservations on its own.
func (s *Server) Sweep() error {
	now := s.cfg.Now()
	s.mu.Lock()
	var abandoned []*upload
	for id, u := range s.uploads {
		if !u.busy && now.Sub(u.created) > protocol.UploadTTL {
			abandoned = append(abandoned, u)
			delete(s.uploads, id)
		}
	}
	s.mu.Unlock()
	var errs []error
	for _, u := range abandoned {
		errs = append(errs, os.RemoveAll(u.dir))
	}
	return errors.Join(errs...)
}

func (s *Server) createEntry(w http.ResponseWriter, r *http.Request) {
	call, ok := s.cacheCall(w, r)
	if !ok {
		return
	}
	if call.caller.WriteScope == "" {
		twirpError(w, http.StatusForbidden, "permission_denied", "cache write denied: this job may not save caches")
		return
	}
	resp, err := retry(r.Context(), s, func(ctx context.Context) (*connect.Response[freelanev1.ReserveCacheResponse], error) {
		return s.cfg.Index.ReserveCache(ctx, connect.NewRequest(&freelanev1.ReserveCacheRequest{
			Caller: call.caller, Key: call.req.Key, Version: call.req.Version,
		}))
	})
	if err != nil {
		s.indexError(w, "reserving cache", err)
		return
	}
	if !resp.Msg.Ok {
		twirpJSON(w, map[string]any{"ok": false, "message": "a cache with this key and version already exists"})
		return
	}
	id := resp.Msg.EntryId
	dir := filepath.Join(s.cfg.Staging, strconv.FormatInt(id, 10))
	// The control plane hands out an abandoned upload's ID again when a later
	// job takes its key over, so drop whatever this node staged for it.
	s.mu.Lock()
	if old := s.uploads[id]; old != nil && old.busy {
		s.mu.Unlock()
		twirpJSON(w, map[string]any{"ok": false, "message": "this cache is still being stored"})
		return
	}
	delete(s.uploads, id)
	s.mu.Unlock()
	if err := os.RemoveAll(dir); err != nil {
		s.fail(w, "clearing upload directory", err)
		return
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		s.fail(w, "creating upload directory", err)
		return
	}
	s.mu.Lock()
	s.uploads[id] = &upload{
		id: id, runner: call.caller.Runner, scope: call.caller.WriteScope, key: call.req.Key, version: call.req.Version,
		target: resp.Msg.UploadUrl, maxSize: resp.Msg.MaxSizeBytes, dir: dir, created: s.cfg.Now(), blocks: map[string]int64{},
	}
	s.mu.Unlock()
	twirpJSON(w, map[string]any{"ok": true, "signedUploadUrl": s.signedURL(r, id)})
}

func (s *Server) finalizeEntry(w http.ResponseWriter, r *http.Request) {
	call, ok := s.cacheCall(w, r)
	if !ok {
		return
	}

	s.mu.Lock()
	u := s.pending(call.caller.Runner, call.caller.WriteScope, call.req.Key, call.req.Version)
	if u == nil || !u.stored {
		s.mu.Unlock()
		twirpJSON(w, map[string]any{"ok": false, "message": "no finished upload for this key and version"})
		return
	}
	delete(s.uploads, u.id)
	s.mu.Unlock()
	if u.size != call.req.SizeBytes {
		twirpJSON(w, map[string]any{"ok": false, "message": fmt.Sprintf("uploaded %d bytes, expected %d", u.size, call.req.SizeBytes)})
		return
	}

	_, err := retry(r.Context(), s, func(ctx context.Context) (*connect.Response[freelanev1.CommitCacheResponse], error) {
		return s.cfg.Index.CommitCache(ctx, connect.NewRequest(&freelanev1.CommitCacheRequest{
			Caller: call.caller, EntryId: u.id, SizeBytes: u.size,
		}))
	})
	if connect.CodeOf(err) == connect.CodeNotFound {
		twirpJSON(w, map[string]any{"ok": false, "message": "the upload expired before it was finalized"})
		return
	}
	if err != nil {
		s.indexError(w, "saving cache", err)
		return
	}
	s.cfg.Logger.Info("saved cache", "runner", u.runner, "scope", u.scope, "key", u.key, "size", u.size)
	twirpJSON(w, map[string]any{"ok": true, "entryId": strconv.FormatInt(u.id, 10)})
}

func (s *Server) downloadURL(w http.ResponseWriter, r *http.Request) {
	call, ok := s.cacheCall(w, r)
	if !ok {
		return
	}
	if len(call.caller.ReadScopes) == 0 {
		twirpError(w, http.StatusForbidden, "permission_denied", "cache read denied: this job may not restore caches")
		return
	}
	resp, err := retry(r.Context(), s, func(ctx context.Context) (*connect.Response[freelanev1.LookupCacheResponse], error) {
		return s.cfg.Index.LookupCache(ctx, connect.NewRequest(&freelanev1.LookupCacheRequest{
			Caller: call.caller, Key: call.req.Key, RestoreKeys: call.req.RestoreKeys, Version: call.req.Version,
		}))
	})
	if err != nil {
		s.indexError(w, "looking up cache", err)
		return
	}
	if !resp.Msg.Found {
		twirpJSON(w, map[string]any{"ok": false})
		return
	}
	twirpJSON(w, map[string]any{"ok": true, "signedDownloadUrl": resp.Msg.DownloadUrl, "matchedKey": resp.Msg.MatchedKey})
}

// receiveArchive takes a Put Blob, Put Block or Put Block List request for an upload.
// See https://learn.microsoft.com/en-us/rest/api/storageservices/put-block.
func (s *Server) receiveArchive(w http.ResponseWriter, r *http.Request) {
	id, ok := s.checkSignature(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	u := s.uploads[id]
	s.mu.Unlock()
	if u == nil {
		http.Error(w, "unknown or expired upload", http.StatusNotFound)
		return
	}

	query := r.URL.Query()
	switch query.Get("comp") {
	case "block":
		s.stageBlock(w, r, u, query.Get("blockid"))
	case "blocklist":
		s.commitBlocks(w, r, u)
	case "":
		if r.ContentLength < 0 || r.ContentLength > u.maxSize {
			http.Error(w, "the upload needs a Content-Length within the cache's archive limit", http.StatusRequestEntityTooLarge)
			return
		}
		s.store(w, r, u, r.Body, r.ContentLength)
	default:
		http.Error(w, "unsupported operation", http.StatusBadRequest)
	}
}

// stageBlock writes one block to disk. Its declared size is counted against
// the upload's limit before any byte is written, so a job can stage at most
// one archive's worth of blocks per upload.
func (s *Server) stageBlock(w http.ResponseWriter, r *http.Request, u *upload, blockID string) {
	if blockID == "" || len(blockID) > base64.StdEncoding.EncodedLen(maxBlockIDLength) {
		http.Error(w, "invalid block id", http.StatusBadRequest)
		return
	}
	size := r.ContentLength
	if size < 0 || size > maxBlockSize {
		http.Error(w, fmt.Sprintf("a block needs a Content-Length of at most %d bytes", maxBlockSize), http.StatusRequestEntityTooLarge)
		return
	}
	s.mu.Lock()
	old, restaged := u.blocks[blockID]
	switch {
	case u.busy || u.stored:
		s.mu.Unlock()
		http.Error(w, "upload already committed", http.StatusConflict)
		return
	case !restaged && len(u.blocks) >= maxBlocks:
		s.mu.Unlock()
		http.Error(w, "too many blocks", http.StatusRequestEntityTooLarge)
		return
	case u.staged-old+size > u.maxSize:
		s.mu.Unlock()
		http.Error(w, "blocks are larger than the cache's archive limit", http.StatusRequestEntityTooLarge)
		return
	}
	u.blocks[blockID] = size
	u.staged += size - old
	s.mu.Unlock()

	err := writeBlock(blockPath(u.dir, blockID), r.Body, size)
	if err != nil {
		s.mu.Lock()
		delete(u.blocks, blockID)
		u.staged -= size
		s.mu.Unlock()
		s.failBlob(w, "staging block", err)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

// writeBlock writes exactly size bytes of body to path.
func writeBlock(path string, body io.Reader, size int64) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	written, err := io.Copy(f, io.LimitReader(body, size+1))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil && written != size {
		err = fmt.Errorf("got %d bytes, Content-Length said %d", written, size)
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

func (s *Server) commitBlocks(w http.ResponseWriter, r *http.Request, u *upload) {
	var list struct {
		IDs []string `xml:",any"`
	}
	err := xml.NewDecoder(io.LimitReader(r.Body, maxRequestBody)).Decode(&list)
	if err != nil || len(list.IDs) == 0 || len(list.IDs) > maxBlocks {
		http.Error(w, "invalid block list", http.StatusBadRequest)
		return
	}
	var size int64
	paths := make([]string, len(list.IDs))
	s.mu.Lock()
	for i, id := range list.IDs {
		n, ok := u.blocks[id]
		if !ok {
			s.mu.Unlock()
			http.Error(w, "block list names a block that was never staged", http.StatusBadRequest)
			return
		}
		size += n
		paths[i] = blockPath(u.dir, id)
	}
	s.mu.Unlock()
	if size > u.maxSize {
		http.Error(w, "archive is larger than the cache's archive limit", http.StatusRequestEntityTooLarge)
		return
	}
	blocks := &blockReader{paths: paths}
	defer blocks.Close()
	s.store(w, r, u, blocks, size)
}

// blockReader reads files one after another, opening each only when its turn
// comes, so a list of thousands of blocks holds one file open at a time.
type blockReader struct {
	paths   []string
	current *os.File
}

func (b *blockReader) Read(p []byte) (int, error) {
	for {
		if b.current == nil {
			if len(b.paths) == 0 {
				return 0, io.EOF
			}
			f, err := os.Open(b.paths[0])
			if err != nil {
				return 0, err
			}
			b.current, b.paths = f, b.paths[1:]
		}
		n, err := b.current.Read(p)
		if err == io.EOF {
			_ = b.current.Close()
			b.current = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (b *blockReader) Close() {
	if b.current != nil {
		_ = b.current.Close()
	}
}

// store PUTs a finished archive to the bucket. Only one store per upload runs.
func (s *Server) store(w http.ResponseWriter, r *http.Request, u *upload, body io.Reader, size int64) {
	s.mu.Lock()
	if u.busy || u.stored {
		s.mu.Unlock()
		http.Error(w, "upload already committed", http.StatusConflict)
		return
	}
	u.busy = true
	s.mu.Unlock()

	err := s.put(r.Context(), u.target, body, size)
	s.mu.Lock()
	u.busy = false
	if err == nil {
		u.stored = true
		u.size = size
	}
	s.mu.Unlock()
	if err != nil {
		s.failBlob(w, "storing archive", err)
		return
	}
	if err := os.RemoveAll(u.dir); err != nil {
		s.cfg.Logger.Warn("removing staged blocks", "error", err)
	}
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) put(ctx context.Context, target string, body io.Reader, size int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, body)
	if err != nil {
		return fmt.Errorf("building bucket upload: %w", err)
	}
	req.ContentLength = size
	if size == 0 {
		req.Body = http.NoBody
	}
	resp, err := s.cfg.Client.Do(req)
	if err != nil {
		return fmt.Errorf("uploading to the bucket: %w", err)
	}
	detail, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("uploading to the bucket: status %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	return nil
}

// forward passes non-cache results calls, such as artifacts, to GitHub. Only
// runners may use it, so it is no open proxy.
func (s *Server) forward(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.runner(w, r); !ok {
		return
	}
	s.proxy.ServeHTTP(w, r)
}

// cacheRequest holds the fields of the three cache calls.
type cacheRequest struct {
	Key         string
	Version     string
	RestoreKeys []string
	SizeBytes   int64
}

type cacheCall struct {
	caller *freelanev1.CacheCaller
	req    cacheRequest
}

// cacheCall authenticates a cache call and decodes its body.
func (s *Server) cacheCall(w http.ResponseWriter, r *http.Request) (cacheCall, bool) {
	runner, ok := s.runner(w, r)
	if !ok {
		return cacheCall{}, false
	}
	tok, err := parseToken(r.Header.Get("Authorization"))
	if err != nil {
		twirpError(w, http.StatusUnauthorized, "unauthenticated", err.Error())
		return cacheCall{}, false
	}
	if err := s.verify.verify(r.Context(), tok); errors.Is(err, errInvalidToken) {
		twirpError(w, http.StatusUnauthorized, "unauthenticated", err.Error())
		return cacheCall{}, false
	} else if err != nil {
		s.fail(w, "verifying runtime token", err)
		return cacheCall{}, false
	}
	req, err := decodeCacheRequest(r.Body)
	if err != nil {
		twirpError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return cacheCall{}, false
	}
	caller := &freelanev1.CacheCaller{Runner: runner, Job: tok.job, ReadScopes: tok.reads, WriteScope: tok.write}
	return cacheCall{caller: caller, req: req}, true
}

// runner names the runner container calling from the request's address.
func (s *Server) runner(w http.ResponseWriter, r *http.Request) (string, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	name, ok := s.cfg.Runners.name(host)
	if !ok {
		twirpError(w, http.StatusForbidden, "permission_denied", "this address is not a runner on this node")
		return "", false
	}
	return name, true
}

// retry repeats an index call while the control plane doesn't know the
// runner's job yet, up to JobWait.
func retry[T any](ctx context.Context, s *Server, call func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, s.cfg.JobWait)
	defer cancel()
	for {
		res, err := call(ctx)
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			return res, err
		}
		select {
		case <-ctx.Done():
			return res, err
		case <-time.After(s.cfg.RetryEvery):
		}
	}
}

// indexError turns a control plane error into a Twirp error the toolkit
// reports, keeping internal details in the agent's log.
func (s *Server) indexError(w http.ResponseWriter, doing string, err error) {
	switch connect.CodeOf(err) {
	case connect.CodePermissionDenied:
		twirpError(w, http.StatusForbidden, "permission_denied", connectMessage(err))
	case connect.CodeInvalidArgument:
		twirpError(w, http.StatusBadRequest, "invalid_argument", connectMessage(err))
	case connect.CodeFailedPrecondition:
		twirpError(w, http.StatusServiceUnavailable, "unavailable", connectMessage(err))
	default:
		s.cfg.Logger.Error(doing, "error", err)
		twirpError(w, http.StatusBadGateway, "unavailable", doing+" failed: the control plane is unreachable")
	}
}

func connectMessage(err error) string {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Message()
	}
	return err.Error()
}

// pending finds an open upload. Callers hold s.mu.
func (s *Server) pending(runner, scope, key, version string) *upload {
	for _, u := range s.uploads {
		if u.runner == runner && u.scope == scope && u.key == key && u.version == version {
			return u
		}
	}
	return nil
}

// signedURL points at this server, on the host the runner used to reach it.
func (s *Server) signedURL(r *http.Request, id int64) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	path := "/upload/" + strconv.FormatInt(id, 10)
	expires := strconv.FormatInt(s.cfg.Now().Add(protocol.UploadTTL).Unix(), 10)
	return scheme + "://" + r.Host + path + "?" + url.Values{"expires": {expires}, "sig": {s.sign(path, expires)}}.Encode()
}

func (s *Server) sign(path, expires string) string {
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(path + "\n" + expires))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) checkSignature(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/upload/"), 10, 64)
	query := r.URL.Query()
	expires, expiresErr := strconv.ParseInt(query.Get("expires"), 10, 64)
	sig, sigErr := hex.DecodeString(query.Get("sig"))
	want, _ := hex.DecodeString(s.sign(r.URL.Path, query.Get("expires")))
	if err != nil || expiresErr != nil || sigErr != nil || !hmac.Equal(sig, want) {
		http.Error(w, "invalid signature", http.StatusForbidden)
		return 0, false
	}
	if s.cfg.Now().Unix() > expires {
		http.Error(w, "signed URL expired", http.StatusForbidden)
		return 0, false
	}
	return id, true
}

func (s *Server) fail(w http.ResponseWriter, doing string, err error) {
	s.cfg.Logger.Error(doing, "error", err)
	twirpError(w, http.StatusInternalServerError, "internal", doing+" failed")
}

func (s *Server) failBlob(w http.ResponseWriter, doing string, err error) {
	s.cfg.Logger.Error(doing, "error", err)
	http.Error(w, doing+" failed", http.StatusInternalServerError)
}

// blockPath hashes the client's block id into a safe file name.
func blockPath(dir, blockID string) string {
	sum := sha256.Sum256([]byte(blockID))
	return filepath.Join(dir, hex.EncodeToString(sum[:]))
}

// decodeCacheRequest reads protobuf JSON, which clients write with either
// lowerCamelCase or proto field names, and int64 as a string or a number.
func decodeCacheRequest(body io.Reader) (cacheRequest, error) {
	var fields map[string]json.RawMessage
	if err := json.NewDecoder(io.LimitReader(body, maxRequestBody)).Decode(&fields); err != nil {
		return cacheRequest{}, fmt.Errorf("decoding request: %w", err)
	}
	lookup := func(camel, snake string) (json.RawMessage, bool) {
		if raw, ok := fields[camel]; ok {
			return raw, true
		}
		raw, ok := fields[snake]
		return raw, ok
	}
	field := func(camel, snake string, into any) error {
		if raw, ok := lookup(camel, snake); ok {
			if err := json.Unmarshal(raw, into); err != nil {
				return fmt.Errorf("decoding %s: %w", camel, err)
			}
		}
		return nil
	}
	var req cacheRequest
	if err := errors.Join(
		field("key", "key", &req.Key),
		field("version", "version", &req.Version),
		field("restoreKeys", "restore_keys", &req.RestoreKeys),
	); err != nil {
		return cacheRequest{}, err
	}
	if raw, ok := lookup("sizeBytes", "size_bytes"); ok {
		n, err := strconv.ParseInt(strings.Trim(string(raw), `"`), 10, 64)
		if err != nil {
			return cacheRequest{}, fmt.Errorf("decoding sizeBytes: %w", err)
		}
		req.SizeBytes = n
	}

	if err := checkKey("key", req.Key); err != nil {
		return cacheRequest{}, err
	}
	if req.Version == "" || len(req.Version) > maxKeyLength {
		return cacheRequest{}, errors.New("version must be 1 to 512 characters")
	}
	if len(req.RestoreKeys) > maxRestoreKeys {
		return cacheRequest{}, fmt.Errorf("at most %d restore keys", maxRestoreKeys)
	}
	for _, k := range req.RestoreKeys {
		if err := checkKey("restore key", k); err != nil {
			return cacheRequest{}, err
		}
	}
	return req, nil
}

func checkKey(name, key string) error {
	if key == "" || len(key) > maxKeyLength || strings.Contains(key, ",") {
		return fmt.Errorf("%s must be 1 to 512 characters without commas", name)
	}
	return nil
}

func twirpJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body) // a failed write means the client left
}

// twirpError writes a Twirp error. See https://twitchtv.github.io/twirp/docs/spec_v7.html#error-codes.
func twirpError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "msg": msg})
}
