package cache

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
)

const (
	version = "v1"
	runner  = "runner-1"
	job     = "job-guid"
	addr    = "127.0.0.1" // httptest clients connect from loopback
)

var (
	mainJob = jobToken(`[{"Scope":"refs/heads/main","Permission":3}]`)
	prJob   = jobToken(`[{"Scope":"refs/pull/7/merge","Permission":3},{"Scope":"refs/heads/main","Permission":1}]`)
	start   = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
)

// jobToken builds a runtime token for job with the given "ac" claim. The fake
// GitHub accepts any token whose signature part is "genuine".
func jobToken(ac string) string {
	return signedToken(map[string]any{"ac": ac, "scp": "Actions.ExampleScope Actions.Results:run-guid:" + job})
}

func signedToken(claims map[string]any) string {
	claims["exp"] = start.Add(30 * 24 * time.Hour).Unix()
	encoded, _ := json.Marshal(claims)
	return "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(encoded) + ".genuine"
}

// fakeGitHub is the results service: it verifies tokens and records forwarded calls.
type fakeGitHub struct {
	mu        sync.Mutex
	checks    int
	forwarded []string
}

func (g *fakeGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !strings.HasSuffix(r.Header.Get("Authorization"), ".genuine") {
		http.Error(w, `{"code":"unauthenticated"}`, http.StatusUnauthorized)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/GetCacheEntryDownloadURL") {
		g.checks++
		_, _ = io.WriteString(w, `{"ok":false}`)
		return
	}
	g.forwarded = append(g.forwarded, r.URL.Path)
	_, _ = io.WriteString(w, `{"ok":true}`)
}

// fakeBucket stores PUT bodies by path and serves them back.
type fakeBucket struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (b *fakeBucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		if int64(len(body)) != r.ContentLength {
			http.Error(w, "length mismatch", http.StatusBadRequest)
			return
		}
		b.objects[r.URL.Path] = body
	case http.MethodGet:
		body, ok := b.objects[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}
}

type entry struct {
	id                  int64
	scope, key, version string
	size                int64
	committed           bool
}

// fakeIndex is the control plane: it matches exact keys within the caller's
// scopes and records the callers it saw. Its matching rules are tested in
// the store package.
type fakeIndex struct {
	bucket string

	mu       sync.Mutex
	entries  []*entry
	callers  []*freelanev1.CacheCaller
	notReady int // FailedPrecondition answers left
	maxSize  int64
	reuse    bool // hand an uncommitted entry's ID to the next reservation, as after its job ended
}

func (x *fakeIndex) see(c *freelanev1.CacheCaller) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.callers = append(x.callers, c)
	if x.notReady > 0 {
		x.notReady--
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("job not started"))
	}
	return nil
}

func (x *fakeIndex) LookupCache(_ context.Context, req *connect.Request[freelanev1.LookupCacheRequest]) (*connect.Response[freelanev1.LookupCacheResponse], error) {
	if err := x.see(req.Msg.Caller); err != nil {
		return nil, err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, scope := range req.Msg.Caller.ReadScopes {
		for _, e := range x.entries {
			if e.committed && e.scope == scope && e.key == req.Msg.Key && e.version == req.Msg.Version {
				return connect.NewResponse(&freelanev1.LookupCacheResponse{Found: true, MatchedKey: e.key, DownloadUrl: x.url(e.id)}), nil
			}
		}
	}
	return connect.NewResponse(&freelanev1.LookupCacheResponse{}), nil
}

func (x *fakeIndex) ReserveCache(_ context.Context, req *connect.Request[freelanev1.ReserveCacheRequest]) (*connect.Response[freelanev1.ReserveCacheResponse], error) {
	if err := x.see(req.Msg.Caller); err != nil {
		return nil, err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, e := range x.entries {
		if e.scope == req.Msg.Caller.WriteScope && e.key == req.Msg.Key && e.version == req.Msg.Version {
			if x.reuse && !e.committed {
				return connect.NewResponse(&freelanev1.ReserveCacheResponse{Ok: true, EntryId: e.id, UploadUrl: x.url(e.id), MaxSizeBytes: x.maxSize}), nil
			}
			return connect.NewResponse(&freelanev1.ReserveCacheResponse{}), nil
		}
	}
	e := &entry{id: int64(len(x.entries) + 1), scope: req.Msg.Caller.WriteScope, key: req.Msg.Key, version: req.Msg.Version}
	x.entries = append(x.entries, e)
	return connect.NewResponse(&freelanev1.ReserveCacheResponse{Ok: true, EntryId: e.id, UploadUrl: x.url(e.id), MaxSizeBytes: x.maxSize}), nil
}

func (x *fakeIndex) CommitCache(_ context.Context, req *connect.Request[freelanev1.CommitCacheRequest]) (*connect.Response[freelanev1.CommitCacheResponse], error) {
	if err := x.see(req.Msg.Caller); err != nil {
		return nil, err
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, e := range x.entries {
		if e.id == req.Msg.EntryId && e.scope == req.Msg.Caller.WriteScope && !e.committed {
			e.committed, e.size = true, req.Msg.SizeBytes
			return connect.NewResponse(&freelanev1.CommitCacheResponse{}), nil
		}
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("no such upload"))
}

func (x *fakeIndex) url(id int64) string {
	return fmt.Sprintf("%s/archives/%d", x.bucket, id)
}

type harness struct {
	t       *testing.T
	server  *Server
	url     string
	runners *Runners
	github  *fakeGitHub
	index   *fakeIndex
	bucket  *fakeBucket
	now     time.Time
}

func newHarness(t *testing.T, maxSize int64) *harness {
	t.Helper()
	github := &fakeGitHub{}
	upstream := httptest.NewServer(github)
	t.Cleanup(upstream.Close)
	bucket := &fakeBucket{objects: map[string][]byte{}}
	bucketServer := httptest.NewServer(bucket)
	t.Cleanup(bucketServer.Close)

	h := &harness{
		t: t, runners: NewRunners(), github: github, bucket: bucket, now: start,
		index: &fakeIndex{bucket: bucketServer.URL, maxSize: maxSize},
	}
	h.runners.Set(map[string]string{addr: runner})
	target, _ := url.Parse(upstream.URL)
	server, err := New(Config{
		Index:      h.index,
		Runners:    h.runners,
		Upstream:   target,
		Client:     http.DefaultClient,
		Staging:    t.TempDir(),
		JobWait:    time.Second,
		RetryEvery: time.Millisecond,
		Now:        func() time.Time { return h.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(server)
	t.Cleanup(front.Close)
	h.server, h.url = server, front.URL
	return h
}

// call makes a cache Twirp call and decodes the response into a map.
func (h *harness) call(token, method string, body any) (int, map[string]any) {
	h.t.Helper()
	encoded, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, h.url+"/twirp/"+cacheService+"/"+method, bytes.NewReader(encoded))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (h *harness) create(token, key string) string {
	h.t.Helper()
	status, created := h.call(token, "CreateCacheEntry", map[string]any{"key": key, "version": version})
	if status != http.StatusOK || created["ok"] != true {
		h.t.Fatalf("create %s = %d %v", key, status, created)
	}
	return created["signedUploadUrl"].(string)
}

func (h *harness) put(target string, body []byte) int {
	h.t.Helper()
	req, _ := http.NewRequest(http.MethodPut, target, bytes.NewReader(body))
	req.Header.Set("x-ms-blob-type", "BlockBlob")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// save runs the toolkit's save flow with a single-shot upload.
func (h *harness) save(token, key string, archive []byte) {
	h.t.Helper()
	if got := h.put(h.create(token, key), archive); got != http.StatusCreated {
		h.t.Fatalf("upload %s = %d", key, got)
	}
	if done := h.finalize(token, key, len(archive)); done["ok"] != true {
		h.t.Fatalf("finalize %s = %v", key, done)
	}
}

func (h *harness) finalize(token, key string, size int) map[string]any {
	h.t.Helper()
	status, done := h.call(token, "FinalizeCacheEntryUpload", map[string]any{"key": key, "version": version, "sizeBytes": fmt.Sprint(size)})
	if status != http.StatusOK {
		h.t.Fatalf("finalize %s = %d %v", key, status, done)
	}
	return done
}

// restore runs the toolkit's restore flow and returns the matched key and archive.
func (h *harness) restore(token, key string) (string, []byte) {
	h.t.Helper()
	status, found := h.call(token, "GetCacheEntryDownloadURL", map[string]any{"key": key, "version": version})
	if status != http.StatusOK {
		h.t.Fatalf("lookup %s = %d %v", key, status, found)
	}
	if found["ok"] != true {
		return "", nil
	}
	resp, err := http.Get(found["signedDownloadUrl"].(string))
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	archive, _ := io.ReadAll(resp.Body)
	return found["matchedKey"].(string), archive
}

func TestSaveThenRestoreThroughTheBucket(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.save(mainJob, "node-abc", []byte("archive"))
	key, archive := h.restore(mainJob, "node-abc")
	if key != "node-abc" || string(archive) != "archive" {
		t.Fatalf("restored %q %q", key, archive)
	}
	if got := string(h.bucket.objects["/archives/1"]); got != "archive" {
		t.Fatalf("bucket holds %q", got)
	}
}

func TestCallsNameTheRunnerAndTheTokensScopes(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.restore(prJob, "deps")
	got := h.index.callers[0]
	want := &freelanev1.CacheCaller{Runner: runner, Job: job, ReadScopes: []string{"refs/pull/7/merge", "refs/heads/main"}, WriteScope: "refs/pull/7/merge"}
	if got.Runner != want.Runner || !slices.Equal(got.ReadScopes, want.ReadScopes) || got.WriteScope != want.WriteScope {
		t.Fatalf("caller = %v, want %v", got, want)
	}
}

func TestWaitsForTheControlPlaneToLearnTheJob(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.index.notReady = 3
	if status, _ := h.call(mainJob, "GetCacheEntryDownloadURL", map[string]any{"key": "deps", "version": version}); status != http.StatusOK {
		t.Fatalf("status = %d, want the call to retry until the job is known", status)
	}
	if len(h.index.callers) != 4 {
		t.Fatalf("index called %d times, want 4", len(h.index.callers))
	}
}

func TestGivesUpWhenTheJobNeverStarts(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.server.cfg.JobWait = 20 * time.Millisecond
	h.index.notReady = 1 << 30
	if status, _ := h.call(mainJob, "GetCacheEntryDownloadURL", map[string]any{"key": "deps", "version": version}); status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", status)
	}
}

func TestRejectsAddressesThatAreNotRunners(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.runners.Set(map[string]string{"10.0.0.9": runner})
	if status, _ := h.call(mainJob, "GetCacheEntryDownloadURL", map[string]any{"key": "deps", "version": version}); status != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", status)
	}
	req, _ := http.NewRequest(http.MethodPost, h.url+"/twirp/github.actions.results.api.v1.ArtifactService/CreateArtifact", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("forward status = %d, want 403 so it is no open proxy", resp.StatusCode)
	}
	if len(h.index.callers) != 0 {
		t.Fatal("the control plane was asked on behalf of an unknown address")
	}
}

func TestVerifiesEachTokenWithGitHubOnce(t *testing.T) {
	h := newHarness(t, 1<<20)
	forged := strings.TrimSuffix(mainJob, ".genuine") + ".forged"
	if status, _ := h.call(forged, "CreateCacheEntry", map[string]any{"key": "deps", "version": version}); status != http.StatusUnauthorized {
		t.Fatalf("forged token status = %d, want 401", status)
	}
	for range 3 {
		h.restore(mainJob, "deps")
	}
	if h.github.checks != 1 {
		t.Fatalf("GitHub checked the token %d times, want once", h.github.checks)
	}
}

func TestJobsWithoutAScopeAreRefusedHere(t *testing.T) {
	h := newHarness(t, 1<<20)
	readOnly := jobToken(`[{"Scope":"refs/heads/main","Permission":1}]`)
	none := jobToken(``)
	if status, _ := h.call(readOnly, "CreateCacheEntry", map[string]any{"key": "deps", "version": version}); status != http.StatusForbidden {
		t.Fatalf("save status = %d, want 403", status)
	}
	if status, _ := h.call(none, "GetCacheEntryDownloadURL", map[string]any{"key": "deps", "version": version}); status != http.StatusForbidden {
		t.Fatalf("restore status = %d, want 403", status)
	}
}

func TestExistingKeysAreNotOverwritten(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.create(mainJob, "deps")
	if _, again := h.call(mainJob, "CreateCacheEntry", map[string]any{"key": "deps", "version": version}); again["ok"] != false {
		t.Fatalf("second create = %v, want ok false", again)
	}
}

func TestFinalizeRejectsWrongSize(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.put(h.create(mainJob, "deps"), []byte("12345"))
	if done := h.finalize(mainJob, "deps", 4); done["ok"] != false {
		t.Fatalf("finalize = %v, want ok false", done)
	}
	if key, _ := h.restore(mainJob, "deps"); key != "" {
		t.Fatal("a rejected upload was restorable")
	}
}

func TestFinalizeNeedsTheArchive(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.create(mainJob, "deps")
	if done := h.finalize(mainJob, "deps", 0); done["ok"] != false {
		t.Fatalf("finalize = %v, want ok false before any upload", done)
	}
}

func TestOnlyTheSavingRunnerFinalizes(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.put(h.create(mainJob, "deps"), []byte("abc"))
	h.runners.Set(map[string]string{addr: "runner-2"})
	if done := h.finalize(mainJob, "deps", 3); done["ok"] != false {
		t.Fatalf("finalize from another runner = %v, want ok false", done)
	}
}

func TestBlockUploadsCommitInBlockListOrder(t *testing.T) {
	h := newHarness(t, 1<<20)
	target := h.create(mainJob, "deps")
	blocks := map[string]string{"YjI=": "world", "YjE=": "hello "}
	for id, data := range blocks { // map order stands in for concurrent uploads
		if status := h.put(target+"&comp=block&blockid="+url.QueryEscape(id), []byte(data)); status != http.StatusCreated {
			t.Fatalf("stage block = %d", status)
		}
	}
	list := `<?xml version="1.0" encoding="utf-8"?><BlockList><Latest>YjE=</Latest><Latest>YjI=</Latest></BlockList>`
	if status := h.put(target+"&comp=blocklist", []byte(list)); status != http.StatusCreated {
		t.Fatalf("commit = %d", status)
	}
	h.finalize(mainJob, "deps", len("hello world"))
	if _, archive := h.restore(mainJob, "deps"); string(archive) != "hello world" {
		t.Fatalf("restored %q", archive)
	}
}

func TestUploadsPastTheLimitAreRefused(t *testing.T) {
	h := newHarness(t, 4)
	target := h.create(mainJob, "deps")
	if status := h.put(target, []byte("12345")); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("single shot = %d, want 413", status)
	}
	h.put(target+"&comp=block&blockid=YjE=", []byte("123"))
	// Staging refuses blocks past the limit before writing them to disk.
	if status := h.put(target+"&comp=block&blockid=YjI=", []byte("45")); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("block past the limit = %d, want 413", status)
	}
	// Restaging a block replaces its size rather than adding to it.
	if status := h.put(target+"&comp=block&blockid=YjE=", []byte("1")); status != http.StatusCreated {
		t.Fatalf("restaged block = %d, want 201", status)
	}
	if status := h.put(target+"&comp=block&blockid=YjI=", []byte("234")); status != http.StatusCreated {
		t.Fatalf("block within the limit = %d, want 201", status)
	}
}

func TestBlocksNeedAContentLength(t *testing.T) {
	h := newHarness(t, 1<<20)
	target := h.create(mainJob, "deps")
	// A reader of unknown length makes the client send the body chunked.
	req, _ := http.NewRequest(http.MethodPut, target+"&comp=block&blockid=YjE=", io.MultiReader(strings.NewReader("abc")))
	req.Header.Set("x-ms-blob-type", "BlockBlob")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("chunked block = %d, want 413", resp.StatusCode)
	}
}

func TestATakenOverUploadStartsClean(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.index.reuse = true
	target := h.create(mainJob, "deps")
	h.put(target+"&comp=block&blockid=YjE=", []byte("stale"))
	// A later job takes the abandoned key over and gets the same entry.
	target = h.create(mainJob, "deps")
	list := `<BlockList><Latest>YjE=</Latest></BlockList>`
	if status := h.put(target+"&comp=blocklist", []byte(list)); status != http.StatusBadRequest {
		t.Fatalf("commit of the old job's block = %d, want 400", status)
	}
}

func TestTokensMustNameTheirJob(t *testing.T) {
	h := newHarness(t, 1<<20)
	anonymous := signedToken(map[string]any{"ac": `[{"Scope":"refs/heads/main","Permission":3}]`})
	if status, _ := h.call(anonymous, "CreateCacheEntry", map[string]any{"key": "deps", "version": version}); status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", status)
	}
}

func TestUploadsCommitOnce(t *testing.T) {
	h := newHarness(t, 1<<20)
	target := h.create(mainJob, "deps")
	h.put(target, []byte("abc"))
	if status := h.put(target, []byte("xyz")); status != http.StatusConflict {
		t.Fatalf("second upload = %d, want 409", status)
	}
}

func TestUploadURLsRejectTamperingAndExpiry(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.create(mainJob, "deps")
	signed := h.create(mainJob, "other")

	tampered := strings.Replace(signed, "/upload/2?", "/upload/1?", 1)
	for name, target := range map[string]string{"tampered": tampered, "unsigned": strings.Split(signed, "?")[0]} {
		if status := h.put(target, []byte("x")); status != http.StatusForbidden {
			t.Fatalf("%s upload = %d, want 403", name, status)
		}
	}
	h.now = h.now.Add(protocol.UploadTTL + time.Second)
	if status := h.put(signed, []byte("x")); status != http.StatusForbidden {
		t.Fatalf("expired upload = %d, want 403", status)
	}
}

func TestForwardsOtherResultsCallsToGitHub(t *testing.T) {
	h := newHarness(t, 1<<20)
	path := "/twirp/github.actions.results.api.v1.ArtifactService/CreateArtifact"
	req, _ := http.NewRequest(http.MethodPost, h.url+path, strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+mainJob)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(h.github.forwarded) != 1 || h.github.forwarded[0] != path {
		t.Fatalf("forward = %d %v", resp.StatusCode, h.github.forwarded)
	}
	if status, _ := h.call(mainJob, "DeleteCacheEntry", map[string]any{}); status != http.StatusNotFound {
		t.Fatalf("unknown cache method = %d, want 404 rather than reaching GitHub's cache", status)
	}
}

func TestAcceptsProtoFieldNames(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.put(h.create(mainJob, "deps"), []byte("abc"))
	if _, done := h.call(mainJob, "FinalizeCacheEntryUpload", map[string]any{"key": "deps", "version": version, "size_bytes": 3}); done["ok"] != true {
		t.Fatalf("finalize = %v", done)
	}
	h.call(mainJob, "GetCacheEntryDownloadURL", map[string]any{"key": "x", "restore_keys": []string{"de"}, "version": version})
	if got := h.index.callers[len(h.index.callers)-1]; got == nil {
		t.Fatal("lookup never reached the index")
	}
}

func TestRejectsInvalidKeys(t *testing.T) {
	h := newHarness(t, 1<<20)
	for _, body := range []map[string]any{
		{"key": "", "version": version},
		{"key": "a,b", "version": version},
		{"key": strings.Repeat("k", 513), "version": version},
		{"key": "deps"},
	} {
		if status, _ := h.call(mainJob, "CreateCacheEntry", body); status != http.StatusBadRequest {
			t.Fatalf("%v: status = %d, want 400", body, status)
		}
	}
}

func TestSweepDropsAbandonedUploads(t *testing.T) {
	h := newHarness(t, 1<<20)
	target := h.create(mainJob, "deps")
	h.now = h.now.Add(protocol.UploadTTL + time.Minute)
	if err := h.server.Sweep(); err != nil {
		t.Fatal(err)
	}
	h.now = start
	if status := h.put(target, []byte("abc")); status != http.StatusNotFound {
		t.Fatalf("upload after sweep = %d, want 404", status)
	}
}
