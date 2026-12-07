// Package cache serves the GitHub Actions cache protocol (v2) next to the
// runners, so actions/cache and the setup-* actions restore from local disk or
// a nearby bucket instead of GitHub's cloud.
//
// Jobs reach it through ACTIONS_RESULTS_URL. Cache calls are answered here;
// every other results call, such as artifact uploads, goes on to GitHub.
// Archives upload through the subset of the Azure Blob protocol the actions
// toolkit speaks, and download with plain ranged GETs.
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
	"io/fs"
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
)

const (
	cacheService = "github.actions.results.api.v1.CacheService"
	indexKey     = "index.json"
	// urlTTL bounds how long signed URLs work and unfinished uploads are kept.
	urlTTL = 6 * time.Hour
	// maxAge drops caches nobody restored for a week, as GitHub does.
	maxAge = 7 * 24 * time.Hour
	// Limits from the actions toolkit's own validation.
	maxKeyLength     = 512
	maxRestoreKeys   = 10
	defaultJobWait   = 30 * time.Second
	maxRequestBody   = 1 << 20
	maxBlockIDLength = 64
	maxBlocks        = 50_000 // Azure's limit per blob
)

// Config sets up a Server.
type Config struct {
	Store Store
	Jobs  *Jobs
	// Upstream is GitHub's results service, where non-cache calls go and
	// runtime tokens are verified.
	Upstream *url.URL
	// Client reaches Upstream.
	Client *http.Client
	// Staging holds uploaded blocks until their archive is committed.
	Staging string
	// MaxSize caps the bytes of all archives together.
	MaxSize int64
	// JobWait is how long a request waits for its runner's JobStarted message. Defaults to 30s.
	JobWait time.Duration
	Now     func() time.Time
	Logger  *slog.Logger
}

// Server is an http.Handler for runners.
type Server struct {
	cfg    Config
	verify *verifier
	proxy  *httputil.ReverseProxy
	secret []byte

	// saveMu orders index writes so an older snapshot never lands last.
	saveMu sync.Mutex

	mu      sync.Mutex
	index   index
	dirty   bool
	uploads map[int64]*upload
}

// upload is an archive between CreateCacheEntry and FinalizeCacheEntryUpload.
type upload struct {
	entry     entry
	dir       string
	committed bool
	// busy is set while the archive is written to the store.
	busy bool
}

// New loads the index from the store and clears blocks left from a previous run.
func New(ctx context.Context, cfg Config) (*Server, error) {
	if cfg.JobWait == 0 {
		cfg.JobWait = defaultJobWait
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

	stored, err := cfg.Store.Get(ctx, indexKey)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.index.NextID = 1
	case err != nil:
		return nil, fmt.Errorf("loading cache index: %w", err)
	default:
		defer func() { _ = stored.Close() }()
		if err := json.NewDecoder(stored).Decode(&s.index); err != nil {
			return nil, fmt.Errorf("decoding cache index %s (delete it to start empty): %w", indexKey, err)
		}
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
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.HasPrefix(path, "/download/"):
		s.serveArchive(w, r)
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
			if err := s.Sweep(ctx); err != nil {
				s.cfg.Logger.Error("sweeping cache", "error", err)
			}
		}
	}
}

// Sweep drops abandoned uploads and stale or excess caches, and saves the
// last-used times that restores updated.
func (s *Server) Sweep(ctx context.Context) error {
	now := s.cfg.Now()
	s.mu.Lock()
	var abandoned []*upload
	for id, u := range s.uploads {
		if !u.busy && now.Sub(u.entry.Created) > urlTTL {
			abandoned = append(abandoned, u)
			delete(s.uploads, id)
		}
	}
	s.mu.Unlock()
	var errs []error
	for _, u := range abandoned {
		errs = append(errs, os.RemoveAll(u.dir))
		if u.committed {
			errs = append(errs, s.cfg.Store.Delete(ctx, archiveKey(u.entry.ID)))
		}
	}
	return errors.Join(append(errs, s.evictAndSave(ctx, false))...)
}

// evictAndSave drops stale and excess entries, saves the index if anything
// changed (or always, when force is set), then deletes the dropped archives.
func (s *Server) evictAndSave(ctx context.Context, force bool) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.Lock()
	dropped := s.index.evict(s.cfg.Now(), s.cfg.MaxSize, maxAge)
	if !force && !s.dirty && len(dropped) == 0 {
		s.mu.Unlock()
		return nil
	}
	snapshot, err := json.Marshal(&s.index)
	s.dirty = false
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("encoding cache index: %w", err)
	}

	if err := s.cfg.Store.Put(ctx, indexKey, strings.NewReader(string(snapshot)), int64(len(snapshot))); err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		return fmt.Errorf("saving cache index: %w", err)
	}
	// Archives go only after the index stops pointing at them.
	var errs []error
	for _, e := range dropped {
		s.cfg.Logger.Info("evicted cache", "repo", e.Repo, "key", e.Key, "size", e.Size)
		errs = append(errs, s.cfg.Store.Delete(ctx, archiveKey(e.ID)))
	}
	return errors.Join(errs...)
}

func (s *Server) createEntry(w http.ResponseWriter, r *http.Request) {
	repo, tok, req, ok := s.cacheCall(w, r)
	if !ok {
		return
	}
	if tok.write == "" {
		twirpError(w, http.StatusForbidden, "permission_denied", "cache write denied: this job may not save caches")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.index.exact(repo, tok.write, req.Key, req.Version) != nil || s.pending(repo, tok.write, req.Key, req.Version) != nil {
		twirpJSON(w, map[string]any{"ok": false, "message": "a cache with this key and version already exists"})
		return
	}
	id := s.index.NextID
	s.index.NextID++
	dir := filepath.Join(s.cfg.Staging, strconv.FormatInt(id, 10))
	if err := os.Mkdir(dir, 0o700); err != nil {
		s.fail(w, "creating upload directory", err)
		return
	}
	s.uploads[id] = &upload{
		dir: dir,
		entry: entry{
			ID: id, Repo: repo, Scope: tok.write, Key: req.Key, Version: req.Version, Created: s.cfg.Now(),
		},
	}
	twirpJSON(w, map[string]any{"ok": true, "signedUploadUrl": s.signedURL(r, "upload", id)})
}

func (s *Server) finalizeEntry(w http.ResponseWriter, r *http.Request) {
	repo, tok, req, ok := s.cacheCall(w, r)
	if !ok {
		return
	}

	s.mu.Lock()
	u := s.pending(repo, tok.write, req.Key, req.Version)
	if u == nil || !u.committed {
		s.mu.Unlock()
		twirpJSON(w, map[string]any{"ok": false, "message": "no finished upload for this key and version"})
		return
	}
	delete(s.uploads, u.entry.ID)
	if u.entry.Size != req.SizeBytes {
		s.mu.Unlock()
		if err := s.cfg.Store.Delete(r.Context(), archiveKey(u.entry.ID)); err != nil {
			s.cfg.Logger.Error("deleting mismatched upload", "error", err)
		}
		twirpJSON(w, map[string]any{"ok": false, "message": fmt.Sprintf("uploaded %d bytes, expected %d", u.entry.Size, req.SizeBytes)})
		return
	}
	saved := u.entry
	saved.LastUsed = s.cfg.Now()
	s.index.Entries = append(s.index.Entries, &saved)
	s.mu.Unlock()

	if err := s.evictAndSave(r.Context(), true); err != nil {
		s.fail(w, "saving cache", err)
		return
	}
	s.cfg.Logger.Info("saved cache", "repo", repo, "scope", saved.Scope, "key", saved.Key, "size", saved.Size)
	twirpJSON(w, map[string]any{"ok": true, "entryId": strconv.FormatInt(saved.ID, 10)})
}

func (s *Server) downloadURL(w http.ResponseWriter, r *http.Request) {
	repo, tok, req, ok := s.cacheCall(w, r)
	if !ok {
		return
	}
	if len(tok.reads) == 0 {
		twirpError(w, http.StatusForbidden, "permission_denied", "cache read denied: this job may not restore caches")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.index.find(repo, tok.reads, req.Key, req.RestoreKeys, req.Version)
	if e == nil {
		twirpJSON(w, map[string]any{"ok": false})
		return
	}
	e.LastUsed = s.cfg.Now()
	s.dirty = true
	twirpJSON(w, map[string]any{"ok": true, "signedDownloadUrl": s.signedURL(r, "download", e.ID), "matchedKey": e.Key})
}

// receiveArchive takes a Put Blob, Put Block or Put Block List request for an upload.
// See https://learn.microsoft.com/en-us/rest/api/storageservices/put-block.
func (s *Server) receiveArchive(w http.ResponseWriter, r *http.Request) {
	id, ok := s.checkSignature(w, r, "upload")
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
		if r.ContentLength < 0 || r.ContentLength > s.cfg.MaxSize {
			http.Error(w, "the upload needs a Content-Length within the cache size", http.StatusRequestEntityTooLarge)
			return
		}
		s.commit(w, r, u, r.Body, r.ContentLength)
	default:
		http.Error(w, "unsupported operation", http.StatusBadRequest)
	}
}

func (s *Server) stageBlock(w http.ResponseWriter, r *http.Request, u *upload, blockID string) {
	if blockID == "" || len(blockID) > base64.StdEncoding.EncodedLen(maxBlockIDLength) {
		http.Error(w, "invalid block id", http.StatusBadRequest)
		return
	}
	f, err := os.Create(blockPath(u.dir, blockID))
	if err != nil {
		s.failBlob(w, "staging block", err)
		return
	}
	written, err := io.Copy(f, io.LimitReader(r.Body, s.cfg.MaxSize+1))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		s.failBlob(w, "staging block", err)
		return
	}
	if written > s.cfg.MaxSize {
		http.Error(w, "block is larger than the cache", http.StatusRequestEntityTooLarge)
		return
	}
	w.WriteHeader(http.StatusCreated)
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
	readers := make([]io.Reader, 0, len(list.IDs))
	var size int64
	for _, id := range list.IDs {
		f, err := os.Open(blockPath(u.dir, id))
		if err != nil {
			http.Error(w, "block list names a block that was never staged", http.StatusBadRequest)
			return
		}
		defer func() { _ = f.Close() }()
		info, err := f.Stat()
		if err != nil {
			s.failBlob(w, "reading staged block", err)
			return
		}
		size += info.Size()
		readers = append(readers, f)
	}
	if size > s.cfg.MaxSize {
		http.Error(w, "archive is larger than the cache", http.StatusRequestEntityTooLarge)
		return
	}
	s.commit(w, r, u, io.MultiReader(readers...), size)
}

// commit writes a finished archive to the store. Only one commit per upload runs.
func (s *Server) commit(w http.ResponseWriter, r *http.Request, u *upload, body io.Reader, size int64) {
	s.mu.Lock()
	if u.busy || u.committed {
		s.mu.Unlock()
		http.Error(w, "upload already committed", http.StatusConflict)
		return
	}
	u.busy = true
	s.mu.Unlock()

	err := s.cfg.Store.Put(r.Context(), archiveKey(u.entry.ID), body, size)
	s.mu.Lock()
	u.busy = false
	if err == nil {
		u.committed = true
		u.entry.Size = size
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

func (s *Server) serveArchive(w http.ResponseWriter, r *http.Request) {
	id, ok := s.checkSignature(w, r, "download")
	if !ok {
		return
	}
	s.mu.Lock()
	found := s.index.get(id) != nil
	s.mu.Unlock()
	if !found {
		http.Error(w, "cache was evicted", http.StatusNotFound)
		return
	}
	tw := &trackingWriter{ResponseWriter: w}
	err := s.cfg.Store.Serve(tw, r, archiveKey(id))
	switch {
	case err == nil:
	case tw.started:
		s.cfg.Logger.Error("download cut short", "error", err)
	case errors.Is(err, fs.ErrNotExist):
		http.Error(w, "cache archive is missing", http.StatusNotFound)
	default:
		s.failBlob(w, "reading archive", err)
	}
}

// forward passes non-cache results calls, such as artifacts, to GitHub. Only
// runners with a job may use it, so it is no open proxy.
func (s *Server) forward(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.caller(w, r); !ok {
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

// cacheCall authenticates a cache call and decodes its body.
func (s *Server) cacheCall(w http.ResponseWriter, r *http.Request) (string, token, cacheRequest, bool) {
	repo, ok := s.caller(w, r)
	if !ok {
		return "", token{}, cacheRequest{}, false
	}
	tok, err := parseToken(r.Header.Get("Authorization"))
	if err != nil {
		twirpError(w, http.StatusUnauthorized, "unauthenticated", err.Error())
		return "", token{}, cacheRequest{}, false
	}
	if err := s.verify.verify(r.Context(), tok); errors.Is(err, errInvalidToken) {
		twirpError(w, http.StatusUnauthorized, "unauthenticated", err.Error())
		return "", token{}, cacheRequest{}, false
	} else if err != nil {
		s.fail(w, "verifying runtime token", err)
		return "", token{}, cacheRequest{}, false
	}
	req, err := decodeCacheRequest(r.Body)
	if err != nil {
		twirpError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return "", token{}, cacheRequest{}, false
	}
	return repo, tok, req, true
}

// caller returns the repository of the job running at the request's address.
func (s *Server) caller(w http.ResponseWriter, r *http.Request) (string, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.JobWait)
	defer cancel()
	repo, err := s.cfg.Jobs.repo(ctx, host)
	if err != nil {
		twirpError(w, http.StatusForbidden, "permission_denied", "this address is not running a job for the pool")
		return "", false
	}
	return repo, true
}

// pending finds an open upload. Callers hold s.mu.
func (s *Server) pending(repo, scope, key, version string) *upload {
	for _, u := range s.uploads {
		e := u.entry
		if e.Repo == repo && e.Scope == scope && e.Key == key && e.Version == version {
			return u
		}
	}
	return nil
}

// signedURL points at this server, on the host the runner used to reach it.
func (s *Server) signedURL(r *http.Request, kind string, id int64) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	path := "/" + kind + "/" + strconv.FormatInt(id, 10)
	expires := strconv.FormatInt(s.cfg.Now().Add(urlTTL).Unix(), 10)
	return scheme + "://" + r.Host + path + "?" + url.Values{"expires": {expires}, "sig": {s.sign(path, expires)}}.Encode()
}

func (s *Server) sign(path, expires string) string {
	return hex.EncodeToString(hmacSHA256(s.secret, path+"\n"+expires))
}

func (s *Server) checkSignature(w http.ResponseWriter, r *http.Request, kind string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/"+kind+"/"), 10, 64)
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

func archiveKey(id int64) string {
	return "archives/" + strconv.FormatInt(id, 10)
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

// trackingWriter notes whether a response has started.
type trackingWriter struct {
	http.ResponseWriter
	started bool
}

func (t *trackingWriter) WriteHeader(status int) {
	t.started = true
	t.ResponseWriter.WriteHeader(status)
}

func (t *trackingWriter) Write(b []byte) (int, error) {
	t.started = true
	return t.ResponseWriter.Write(b)
}
