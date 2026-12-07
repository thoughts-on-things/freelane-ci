package docker

import (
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

	"github.com/thoughts-on-things/freelane-ci/internal/autoscaler"
)

type call struct {
	method, path, query, body string
}

// fakeEngine records requests and answers from a table keyed by "METHOD /path".
func fakeEngine(t *testing.T, responses map[string]string) (*Backend, *[]call) {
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
	backend := New(server.Client(), server.URL, Config{
		Image:    "runner:1",
		Owner:    "https://github.com/my-org#7",
		Network:  "runners",
		NanoCPUs: 2_000_000_000,
		Memory:   3 << 30,
		Env:      []string{"ACTIONS_RESULTS_URL=http://freelaned:8080/"},
	})
	return backend, &calls
}

func TestStartCreatesAutoRemovedLabelledContainer(t *testing.T) {
	backend, calls := fakeEngine(t, map[string]string{
		"POST /containers/create":       `201 {"Id":"abc"}`,
		"POST /containers/pool-1/start": `204 `,
	})
	err := backend.Start(t.Context(), autoscaler.Runner{Name: "pool-1", ID: 9, JITConfig: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	create := (*calls)[0]
	if create.query != "name=pool-1" {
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
	if body.Image != "runner:1" || !slices.Equal(body.Env, []string{"FREELANE_JIT_CONFIG=secret", "ACTIONS_RESULTS_URL=http://freelaned:8080/"}) {
		t.Fatalf("image/env = %q %q", body.Image, body.Env)
	}
	if body.Labels[ownerLabel] != "https://github.com/my-org#7" || body.Labels[runnerIDLabel] != "9" {
		t.Fatalf("labels = %v", body.Labels)
	}
	h := body.HostConfig
	if !h.AutoRemove || h.NetworkMode != "runners" || h.NanoCpus != 2_000_000_000 || h.Memory != 3<<30 || h.Privileged || !slices.Equal(h.CapDrop, []string{"NET_RAW"}) {
		t.Fatalf("host config = %+v", h)
	}
}

func TestStartRemovesContainerThatFailsToStart(t *testing.T) {
	backend, calls := fakeEngine(t, map[string]string{
		"POST /containers/create":       `201 {"Id":"abc"}`,
		"POST /containers/pool-1/start": `500 {"message":"no network runners"}`,
		"DELETE /containers/pool-1":     `204 `,
	})
	err := backend.Start(t.Context(), autoscaler.Runner{Name: "pool-1", ID: 9, JITConfig: "secret"})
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
		case "POST /containers/pool-1/start":
			cancel() // shutdown arrives mid-start
			http.Error(w, `{"message":"canceled"}`, http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(server.Close)
	backend := New(server.Client(), server.URL, Config{Image: "runner:1", Owner: "pool"})

	if err := backend.Start(ctx, autoscaler.Runner{Name: "pool-1"}); err == nil {
		t.Fatal("want error")
	}
	if last := calls[len(calls)-1]; last != "DELETE /containers/pool-1" {
		t.Fatalf("calls = %v, want a final DELETE", calls)
	}
}

func TestRemoveToleratesGoneContainers(t *testing.T) {
	for _, status := range []string{"204 ", "404 {}", "409 {}"} {
		backend, calls := fakeEngine(t, map[string]string{"DELETE /containers/pool-1": status})
		if err := backend.Remove(t.Context(), "pool-1"); err != nil {
			t.Fatalf("%s: %v", status, err)
		}
		if (*calls)[0].query != "force=true" {
			t.Fatalf("query = %q", (*calls)[0].query)
		}
	}
}

func TestRemoveReturnsEngineErrors(t *testing.T) {
	backend, _ := fakeEngine(t, map[string]string{"DELETE /containers/pool-1": `500 {"message":"boom"}`})
	if err := backend.Remove(t.Context(), "pool-1"); err == nil {
		t.Fatal("want error")
	}
}

func TestListReturnsThisOwnersRunners(t *testing.T) {
	backend, calls := fakeEngine(t, map[string]string{
		"GET /containers/json": `200 [{"Names":["/pool-1"],"Labels":{"dev.freelane.runner-id":"9"},` +
			`"NetworkSettings":{"Networks":{"other":{"IPAddress":"10.9.0.4"},"runners":{"IPAddress":"172.20.0.3"}}}}]`,
	})
	runners, err := backend.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := []autoscaler.Runner{{Name: "pool-1", ID: 9, Addr: "172.20.0.3"}}; !slices.Equal(runners, want) {
		t.Fatalf("runners = %+v, want %+v", runners, want)
	}
	if q := (*calls)[0].query; !strings.Contains(q, url.QueryEscape("dev.freelane.owner=https://github.com/my-org#7")) {
		t.Fatalf("query = %q, want an owner label filter", q)
	}
}

func TestPullReportsErrorsInTheProgressStream(t *testing.T) {
	backend, calls := fakeEngine(t, map[string]string{
		"POST /images/create": `200 {"status":"Pulling"}` + "\n" + `{"error":"manifest unknown"}`,
	})
	err := backend.Pull(t.Context())
	if err == nil || !strings.Contains(err.Error(), "manifest unknown") {
		t.Fatalf("err = %v, want manifest unknown", err)
	}
	if (*calls)[0].query != "fromImage=runner%3A1" {
		t.Fatalf("query = %q", (*calls)[0].query)
	}
}
