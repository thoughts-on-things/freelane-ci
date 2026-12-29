package docker

import (
	"archive/tar"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/thoughts-on-things/freelane-ci/internal/engine"
)

type call struct {
	method, path, query, body string
}

// fakeEngine records requests and answers from a table keyed by "METHOD /path".
func fakeEngine(t *testing.T, responses map[string]string) (*Engine, *[]call) {
	t.Helper()
	var calls []call
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, call{r.Method, r.URL.Path, r.URL.RawQuery, string(body)})
		key := r.Method + " " + r.URL.Path
		response, ok := responses[key]
		if !ok {
			http.Error(w, `{"message":"unexpected `+key+`"}`, http.StatusInternalServerError)
			return
		}
		status, payload, _ := strings.Cut(response, " ")
		code, _ := strconv.Atoi(status)
		w.WriteHeader(code)
		_, _ = io.WriteString(w, payload)
	}))
	t.Cleanup(server.Close)
	engine := New(server.Client(), server.URL, Config{
		Agent:   "agent-7",
		Network: "runners",
		Env:     []string{"ACTIONS_RESULTS_URL=http://cache:8080/"},
	})
	return engine, &calls
}

func TestStartCreatesAutoRemovedLabelledContainer(t *testing.T) {
	backend, calls := fakeEngine(t, map[string]string{
		"POST /containers/create":               `201 {"Id":"abc"}`,
		"POST /containers/linux-abcd2345/start": `204 `,
	})
	if err := backend.Start(t.Context(), runner); err != nil {
		t.Fatal(err)
	}
	create := (*calls)[0]
	if create.query != "name=linux-abcd2345" {
		t.Fatalf("query = %q", create.query)
	}
	var body struct {
		Image      string
		Env        []string
		Labels     map[string]string
		HostConfig struct {
			AutoRemove  bool
			NetworkMode string
			NanoCpus    int64
			Memory      int64
			Privileged  bool
			CapDrop     []string
		}
	}
	if err := json.Unmarshal([]byte(create.body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Image != "runner:1" || !slices.Equal(body.Env, []string{"FREELANE_JIT_CONFIG=secret", "ACTIONS_RESULTS_URL=http://cache:8080/"}) {
		t.Fatalf("image/env = %q %q", body.Image, body.Env)
	}
	if body.Labels[agentLabel] != "agent-7" || body.Labels[poolLabel] != "linux" {
		t.Fatalf("labels = %v", body.Labels)
	}
	h := body.HostConfig
	if !h.AutoRemove || h.NetworkMode != "runners" || h.NanoCpus != 2_000_000_000 || h.Memory != 3<<30 || h.Privileged || !slices.Equal(h.CapDrop, []string{"NET_RAW"}) {
		t.Fatalf("host config = %+v", h)
	}
}

// A workstation's container gets the owner hook before it starts, at a path
// the runner is told about and the job can't write.
func TestStartInstallsTheOwnerHook(t *testing.T) {
	backend, calls := fakeEngine(t, map[string]string{
		"POST /containers/create":                `201 {"Id":"abc"}`,
		"PUT /containers/linux-abcd2345/archive": `200 `,
		"POST /containers/linux-abcd2345/start":  `204 `,
	})
	r := runner
	r.Owner = "octocat"
	if err := backend.Start(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 3 || (*calls)[1].method != http.MethodPut || (*calls)[1].query != "path=%2F" {
		t.Fatalf("calls = %+v, want create, archive at /, start", *calls)
	}
	if !strings.Contains((*calls)[0].body, `"ACTIONS_RUNNER_HOOK_JOB_STARTED=/freelane/owner-check.sh"`) {
		t.Fatalf("create = %s, want the hook variable", (*calls)[0].body)
	}
	files := map[string]string{}
	archive := tar.NewReader(strings.NewReader((*calls)[1].body))
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(archive)
		files[header.Name] = string(body)
	}
	if !strings.Contains(files["freelane/owner-check.sh"], "owner='octocat'") {
		t.Fatalf("archive = %v, want the hook for octocat", files)
	}
	r.Owner = "o'brien"
	if err := backend.Start(t.Context(), r); err == nil || !strings.Contains(err.Error(), "not a GitHub login") {
		t.Fatalf("bad owner: %v", err)
	}
}

func TestStartRemovesContainerThatFailsToStart(t *testing.T) {
	backend, calls := fakeEngine(t, map[string]string{
		"POST /containers/create":               `201 {"Id":"abc"}`,
		"POST /containers/linux-abcd2345/start": `500 {"message":"no network runners"}`,
		"GET /containers/linux-abcd2345/json":   ours,
		"DELETE /containers/linux-abcd2345":     `204 `,
	})
	err := backend.Start(t.Context(), runner)
	if err == nil || !strings.Contains(err.Error(), "no network runners") {
		t.Fatalf("err = %v, want the engine's message", err)
	}
	if last := (*calls)[len(*calls)-1]; last.method != http.MethodDelete {
		t.Fatalf("last call = %+v, want DELETE", last)
	}
}

func TestStartCleansUpEvenWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.Method + " " + r.URL.Path {
		case "POST /containers/create":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"Id":"abc"}`)
		case "POST /containers/linux-abcd2345/start":
			cancel() // shutdown arrives mid-start
			http.Error(w, `{"message":"canceled"}`, http.StatusInternalServerError)
		case "GET /containers/linux-abcd2345/json":
			_, _ = io.WriteString(w, strings.TrimPrefix(ours, "200 "))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(server.Close)
	engine := New(server.Client(), server.URL, Config{Agent: "agent-7"})

	if err := engine.Start(ctx, runner); err == nil {
		t.Fatal("want error")
	}
	if last := calls[len(calls)-1]; last != "DELETE /containers/linux-abcd2345" {
		t.Fatalf("calls = %v, want a final DELETE", calls)
	}
}

func TestRemoveToleratesGoneContainers(t *testing.T) {
	for _, status := range []string{"204 ", "404 {}", "409 {}"} {
		backend, calls := fakeEngine(t, map[string]string{
			"GET /containers/linux-abcd2345/json": ours,
			"DELETE /containers/linux-abcd2345":   status,
		})
		if err := backend.Remove(t.Context(), "linux-abcd2345"); err != nil {
			t.Fatalf("%s: %v", status, err)
		}
		if (*calls)[1].query != "force=true" {
			t.Fatalf("query = %q", (*calls)[1].query)
		}
	}
	backend, calls := fakeEngine(t, map[string]string{"GET /containers/linux-abcd2345/json": `404 {}`})
	if err := backend.Remove(t.Context(), "linux-abcd2345"); err != nil || len(*calls) != 1 {
		t.Fatalf("err = %v, calls = %v, want done after the 404", err, *calls)
	}
}

func TestRemoveReturnsEngineErrors(t *testing.T) {
	backend, _ := fakeEngine(t, map[string]string{
		"GET /containers/linux-abcd2345/json": ours,
		"DELETE /containers/linux-abcd2345":   `500 {"message":"boom"}`,
	})
	if err := backend.Remove(t.Context(), "linux-abcd2345"); err == nil {
		t.Fatal("want error")
	}
}

func TestRemoveRefusesOtherContainers(t *testing.T) {
	backend, calls := fakeEngine(t, map[string]string{
		"GET /containers/buildkit-abcd2345/json": `200 {"Config":{"Labels":{}}}`,
		"GET /containers/linux-abcd2345/json":    `200 {"Config":{"Labels":{"dev.freelane.agent":"agent-8"}}}`,
	})
	for _, name := range []string{"buildkit-abcd2345", "linux-abcd2345", "../../images/x", "buildkit"} {
		if err := backend.Remove(t.Context(), name); err == nil {
			t.Errorf("Remove(%q) succeeded, want refused", name)
		}
	}
	for _, c := range *calls {
		if c.method == http.MethodDelete {
			t.Fatalf("deleted %s", c.path)
		}
	}
}

func TestStartRefusesNamesThatAreNotRunners(t *testing.T) {
	backend, calls := fakeEngine(t, nil)
	for _, name := range []string{"", "../containers/x", "linux/abcd2345", "Linux-ABCD2345"} {
		bad := runner
		bad.Name = name
		if err := backend.Start(t.Context(), bad); err == nil {
			t.Errorf("Start(%q) succeeded, want refused", name)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("calls = %v, want none", *calls)
	}
}

func TestStartPullsAMissingImageOnce(t *testing.T) {
	creates := 0
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		switch r.Method + " " + r.URL.Path {
		case "POST /containers/create":
			creates++
			if creates == 1 {
				http.Error(w, `{"message":"No such image: runner:1"}`, http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusCreated)
		case "POST /images/create":
			_, _ = io.WriteString(w, `{"status":"Downloaded newer image"}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(server.Close)
	if err := New(server.Client(), server.URL, Config{Agent: "agent-7"}).Start(t.Context(), runner); err != nil {
		t.Fatal(err)
	}
	want := []string{"POST /containers/create?name=linux-abcd2345", "POST /images/create?fromImage=runner%3A1", "POST /containers/create?name=linux-abcd2345", "POST /containers/linux-abcd2345/start?"}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestStartReportsPullErrorsFromTheProgressStream(t *testing.T) {
	backend, _ := fakeEngine(t, map[string]string{
		"POST /containers/create": `404 {"message":"No such image"}`,
		"POST /images/create":     `200 {"status":"Pulling"}` + "\n" + `{"error":"manifest unknown"}`,
	})
	err := backend.Start(t.Context(), runner)
	if err == nil || !strings.Contains(err.Error(), "manifest unknown") {
		t.Fatalf("err = %v, want manifest unknown", err)
	}
}

func TestListReturnsThisAgentsContainers(t *testing.T) {
	backend, calls := fakeEngine(t, map[string]string{
		"GET /containers/json": `200 [{"Names":["/linux-abcd2345"],"Labels":{"dev.freelane.pool":"linux"},` +
			`"NetworkSettings":{"Networks":{"other":{"IPAddress":"10.9.0.4"},"runners":{"IPAddress":"172.20.0.3"}}}},` +
			`{"Names":["/linux-efgh6789"],"Labels":{"dev.freelane.pool":"linux"},"NetworkSettings":{"Networks":{}}}]`,
	})
	containers, err := backend.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []engine.Container{{Name: "linux-abcd2345", Pool: "linux", Addr: "172.20.0.3"}, {Name: "linux-efgh6789", Pool: "linux"}}
	if !slices.Equal(containers, want) {
		t.Fatalf("containers = %+v, want %+v", containers, want)
	}
	q, _ := url.ParseQuery((*calls)[0].query)
	if q.Get("all") != "true" || !strings.Contains(q.Get("filters"), "dev.freelane.agent=agent-7") {
		t.Fatalf("query = %v, want every container with this agent's label", q)
	}
}

// ours answers an inspect of a container this agent started.
const ours = `200 {"Config":{"Labels":{"dev.freelane.agent":"agent-7"}}}`

var runner = engine.Runner{Name: "linux-abcd2345", Pool: "linux", Image: "runner:1", JITConfig: "secret", NanoCPUs: 2_000_000_000, Memory: 3 << 30}
