package cache

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	repo    = "my-org/app"
	version = "v1"
	runner  = "127.0.0.1" // httptest clients connect from loopback
)

var (
	mainJob = jobToken(`[{"Scope":"refs/heads/main","Permission":3}]`)
	prJob   = jobToken(`[{"Scope":"refs/pull/7/merge","Permission":3},{"Scope":"refs/heads/main","Permission":1}]`)
	start   = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
)

// jobToken builds a runtime token with the given "ac" claim. The fake GitHub
// accepts any token whose signature part is "genuine".
func jobToken(ac string) string {
	claims, _ := json.Marshal(map[string]any{"ac": ac, "exp": start.Add(30 * 24 * time.Hour).Unix()})
	return "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(claims) + ".genuine"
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

type harness struct {
	t      *testing.T
	server *Server
	url    string
	jobs   *Jobs
	github *fakeGitHub
	store  Store
	now    time.Time
}

func newHarness(t *testing.T, maxSize int64) *harness {
	t.Helper()
	github := &fakeGitHub{}
	upstream := httptest.NewServer(github)
	t.Cleanup(upstream.Close)
	store, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, jobs: NewJobs(), github: github, store: store, now: start}
	h.jobs.Set(map[string]string{runner: repo})
	h.start(upstream.URL, maxSize)
	return h
}

// start (re)creates the server over the same store, as a daemon restart does.
func (h *harness) start(upstream string, maxSize int64) {
	h.t.Helper()
	target, _ := url.Parse(upstream)
	server, err := New(h.t.Context(), Config{
		Store:    h.store,
		Jobs:     h.jobs,
		Upstream: target,
		Client:   http.DefaultClient,
		Staging:  h.t.TempDir(),
		MaxSize:  maxSize,
		JobWait:  50 * time.Millisecond,
		Now:      func() time.Time { return h.now },
	})
	if err != nil {
		h.t.Fatal(err)
	}
	front := httptest.NewServer(server)
	h.t.Cleanup(front.Close)
	h.server, h.url = server, front.URL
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
	status, created := h.call(token, "CreateCacheEntry", map[string]any{"key": key, "version": version})
	if status != http.StatusOK || created["ok"] != true {
		h.t.Fatalf("create %s = %d %v", key, status, created)
	}
	if got := h.put(created["signedUploadUrl"].(string), archive); got != http.StatusCreated {
		h.t.Fatalf("upload %s = %d", key, got)
	}
	h.finalize(token, key, len(archive))
}

func (h *harness) finalize(token, key string, size int) {
	h.t.Helper()
	status, done := h.call(token, "FinalizeCacheEntryUpload", map[string]any{"key": key, "version": version, "sizeBytes": fmt.Sprint(size)})
	if status != http.StatusOK || done["ok"] != true {
		h.t.Fatalf("finalize %s = %d %v", key, status, done)
	}
}

// restore runs the toolkit's restore flow and returns the matched key and archive.
func (h *harness) restore(token, key string, restoreKeys ...string) (string, []byte) {
	h.t.Helper()
	status, found := h.call(token, "GetCacheEntryDownloadURL", map[string]any{"key": key, "restoreKeys": restoreKeys, "version": version})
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
	if resp.StatusCode != http.StatusOK {
		h.t.Fatalf("download %s = %d", key, resp.StatusCode)
	}
	archive, _ := io.ReadAll(resp.Body)
	return found["matchedKey"].(string), archive
}

func TestSaveThenRestoreExactKey(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.save(mainJob, "node-abc", []byte("archive"))
	key, archive := h.restore(mainJob, "node-abc")
	if key != "node-abc" || string(archive) != "archive" {
		t.Fatalf("restored %q %q", key, archive)
	}
}

func TestRestoreFallsBackToNewestPrefixMatch(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.save(mainJob, "node-old", []byte("old"))
	h.now = h.now.Add(time.Minute)
	h.save(mainJob, "node-new", []byte("new"))
	h.save(mainJob, "go-1", []byte("go"))

	if key, _ := h.restore(mainJob, "node-missing", "go-", "node-"); key != "go-1" {
		t.Fatalf("matched %q, want the first restore key that hits", key)
	}
	if key, _ := h.restore(mainJob, "node-missing", "node-"); key != "node-new" {
		t.Fatalf("matched %q, want the newest node- entry", key)
	}
	if key, _ := h.restore(mainJob, "node-"); key != "node-new" {
		t.Fatalf("matched %q, want key itself to prefix-match", key)
	}
	if key, _ := h.restore(mainJob, "rust-", "ruby-"); key != "" {
		t.Fatalf("matched %q, want a miss", key)
	}
}

func TestBranchesReadTheirOwnCachesThenTheBase(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.save(mainJob, "deps", []byte("main"))
	if _, archive := h.restore(prJob, "deps"); string(archive) != "main" {
		t.Fatalf("pull request restored %q, want main's cache", archive)
	}
	h.save(prJob, "deps", []byte("pr")) // same key, the PR's own scope
	if _, archive := h.restore(prJob, "deps"); string(archive) != "pr" {
		t.Fatalf("pull request restored %q, want its own cache first", archive)
	}
	if _, archive := h.restore(mainJob, "deps"); string(archive) != "main" {
		t.Fatalf("main restored %q, want only main's cache", archive)
	}
}

func TestRepositoriesNeverShareCaches(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.save(mainJob, "deps", []byte("app"))
	h.jobs.Set(map[string]string{runner: "my-org/other"})
	if key, _ := h.restore(mainJob, "deps"); key != "" {
		t.Fatalf("other repository restored %q", key)
	}
}

func TestRequestWaitsForTheRunnersJobToStart(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.jobs.Set(nil)
	h.server.cfg.JobWait = 5 * time.Second
	go func() {
		time.Sleep(20 * time.Millisecond)
		h.jobs.Set(map[string]string{runner: repo})
	}()
	if status, _ := h.call(mainJob, "GetCacheEntryDownloadURL", map[string]any{"key": "deps", "version": version}); status != http.StatusOK {
		t.Fatalf("status = %d, want the call to wait for JobStarted", status)
	}
}

func TestRejectsAddressesWithoutAJob(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.jobs.Set(map[string]string{"10.0.0.9": repo})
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

func TestJobsWithoutWriteScopeCannotSave(t *testing.T) {
	h := newHarness(t, 1<<20)
	readOnly := jobToken(`[{"Scope":"refs/heads/main","Permission":1}]`)
	if status, _ := h.call(readOnly, "CreateCacheEntry", map[string]any{"key": "deps", "version": version}); status != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", status)
	}
}

func TestCacheEntriesAreImmutable(t *testing.T) {
	h := newHarness(t, 1<<20)
	if _, created := h.call(mainJob, "CreateCacheEntry", map[string]any{"key": "deps", "version": version}); created["ok"] != true {
		t.Fatalf("create = %v", created)
	}
	if _, again := h.call(mainJob, "CreateCacheEntry", map[string]any{"key": "deps", "version": version}); again["ok"] != false {
		t.Fatalf("second create = %v, want ok false while the first uploads", again)
	}
}

func TestFinalizeRejectsWrongSize(t *testing.T) {
	h := newHarness(t, 1<<20)
	_, created := h.call(mainJob, "CreateCacheEntry", map[string]any{"key": "deps", "version": version})
	h.put(created["signedUploadUrl"].(string), []byte("12345"))
	_, done := h.call(mainJob, "FinalizeCacheEntryUpload", map[string]any{"key": "deps", "version": version, "sizeBytes": "4"})
	if done["ok"] != false {
		t.Fatalf("finalize = %v, want ok false", done)
	}
	if key, _ := h.restore(mainJob, "deps"); key != "" {
		t.Fatal("a rejected upload was restorable")
	}
}

func TestBlockUploadsCommitInBlockListOrder(t *testing.T) {
	h := newHarness(t, 1<<20)
	_, created := h.call(mainJob, "CreateCacheEntry", map[string]any{"key": "deps", "version": version})
	target := created["signedUploadUrl"].(string)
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

func TestDownloadsHonorRange(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.save(mainJob, "deps", []byte("0123456789"))
	_, found := h.call(mainJob, "GetCacheEntryDownloadURL", map[string]any{"key": "deps", "version": version})
	req, _ := http.NewRequest(http.MethodGet, found["signedDownloadUrl"].(string), nil)
	req.Header.Set("Range", "bytes=2-4")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || string(body) != "234" {
		t.Fatalf("range = %d %q", resp.StatusCode, body)
	}
}

func TestSignedURLsRejectTamperingAndExpiry(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.save(mainJob, "deps", []byte("x"))
	h.save(mainJob, "other", []byte("y"))
	_, found := h.call(mainJob, "GetCacheEntryDownloadURL", map[string]any{"key": "deps", "version": version})
	signed := found["signedDownloadUrl"].(string)

	tampered := strings.Replace(signed, "/download/1?", "/download/2?", 1)
	for name, target := range map[string]string{"tampered": tampered, "unsigned": strings.Split(signed, "?")[0]} {
		resp, err := http.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s download = %d, want 403", name, resp.StatusCode)
		}
	}
	h.now = h.now.Add(urlTTL + time.Second)
	resp, err := http.Get(signed)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expired download = %d, want 403", resp.StatusCode)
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
	_, created := h.call(mainJob, "CreateCacheEntry", map[string]any{"key": "deps", "version": version})
	h.put(created["signedUploadUrl"].(string), []byte("abc"))
	if _, done := h.call(mainJob, "FinalizeCacheEntryUpload", map[string]any{"key": "deps", "version": version, "size_bytes": 3}); done["ok"] != true {
		t.Fatalf("finalize = %v", done)
	}
	if _, found := h.call(mainJob, "GetCacheEntryDownloadURL", map[string]any{"key": "x", "restore_keys": []string{"de"}, "version": version}); found["matchedKey"] != "deps" {
		t.Fatalf("lookup = %v", found)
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

func TestEvictsLeastRecentlyUsedPastMaxSize(t *testing.T) {
	h := newHarness(t, 10)
	h.save(mainJob, "a", []byte("aaaa"))
	h.now = h.now.Add(time.Minute)
	h.save(mainJob, "b", []byte("bbbb"))
	h.now = h.now.Add(time.Minute)
	h.restore(mainJob, "a") // a is now the most recently used
	h.now = h.now.Add(time.Minute)
	h.save(mainJob, "c", []byte("cccc"))

	if key, _ := h.restore(mainJob, "b"); key != "" {
		t.Fatal("b should have been evicted")
	}
	for _, key := range []string{"a", "c"} {
		if got, _ := h.restore(mainJob, key); got != key {
			t.Fatalf("%s was evicted", key)
		}
	}
}

func TestSweepDropsCachesUnusedForAWeek(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.save(mainJob, "old", []byte("x"))
	h.now = h.now.Add(maxAge - time.Hour)
	h.save(mainJob, "new", []byte("y"))
	h.now = h.now.Add(2 * time.Hour)
	if err := h.server.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if key, _ := h.restore(mainJob, "old"); key != "" {
		t.Fatal("old should have been dropped")
	}
	if key, _ := h.restore(mainJob, "new"); key != "new" {
		t.Fatal("new should be kept")
	}
}

func TestSweepDropsAbandonedUploads(t *testing.T) {
	h := newHarness(t, 1<<20)
	_, created := h.call(mainJob, "CreateCacheEntry", map[string]any{"key": "deps", "version": version})
	h.put(created["signedUploadUrl"].(string), []byte("abc"))
	h.now = h.now.Add(urlTTL + time.Minute)
	if err := h.server.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, again := h.call(mainJob, "CreateCacheEntry", map[string]any{"key": "deps", "version": version}); again["ok"] != true {
		t.Fatalf("create after sweep = %v, want the key free again", again)
	}
	if _, err := h.store.Get(t.Context(), archiveKey(1)); err == nil {
		t.Fatal("abandoned archive is still stored")
	}
}

func TestCachesSurviveARestart(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.save(mainJob, "deps", []byte("kept"))
	upstream := h.server.cfg.Upstream.String()
	h.start(upstream, 1<<20)
	if _, archive := h.restore(mainJob, "deps"); string(archive) != "kept" {
		t.Fatalf("restored %q after restart", archive)
	}
	h.save(mainJob, "next", []byte("x"))
	if got := h.server.index.get(2); got == nil || got.Key != "next" {
		t.Fatalf("entry 2 = %+v, want ids to continue after a restart", got)
	}
}

func TestRunnersWithoutAStartedJobGetNoCache(t *testing.T) {
	h := newHarness(t, 1<<20)
	h.jobs.Set(map[string]string{runner: ""})
	if !h.jobs.Runner(runner) || h.jobs.Runner("10.0.0.9") {
		t.Fatal("Runner should know runner addresses only")
	}
	if status, _ := h.call(mainJob, "GetCacheEntryDownloadURL", map[string]any{"key": "deps", "version": version}); status != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 until the job's repository is known", status)
	}
}
