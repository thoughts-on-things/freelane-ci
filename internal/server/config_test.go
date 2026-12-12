package server

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/thoughts-on-things/freelane-ci/internal/console"
	"github.com/thoughts-on-things/freelane-ci/internal/protocol"
	"github.com/thoughts-on-things/freelane-ci/internal/store"
)

const pools = `
pools:
  linux:
    scope: my-org
    cpus: 2
    memory: 4g
    max_runners: 3
  arm:
    scope: my-org/app
    arch: arm64
    image: runner:2
    runner_group_id: 4
    min_runners: 1
    max_runners: 1
`

func env(overrides map[string]string) func(string) string {
	base := map[string]string{
		"FREELANE_DATABASE_URL":         "postgres://db/freelane",
		"FREELANE_PUBLIC_URL":           "https://ci.example.com/",
		"FREELANE_APP_ID":               "1",
		"FREELANE_APP_KEY":              "key",
		"FREELANE_AUTH":                 "github",
		"FREELANE_GITHUB_CLIENT_ID":     "id",
		"FREELANE_GITHUB_CLIENT_SECRET": "secret",
		"FREELANE_GITHUB_ORG":           "my-org",
		"FREELANE_GITHUB_ADMIN_TEAM":    "ci-admins",
		"FREELANE_TRUSTED_PROXIES":      "172.30.0.0/24",
		"FREELANE_POOLS_YAML":           pools,
	}
	for k, v := range overrides {
		base[k] = v
	}
	return func(key string) string { return base[key] }
}

func noFile(string) ([]byte, error) { return nil, os.ErrNotExist }

const version = "sha-abc1234"

func TestLoad(t *testing.T) {
	cfg, err := Load(env(nil), noFile, version)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublicURL.String() != "https://ci.example.com" || cfg.Listen != ":8080" || cfg.JobRetention.Hours() != 90*24 || cfg.Cache.Bucket != "" ||
		cfg.GitHubAdminTeam != "ci-admins" || len(cfg.TrustedProxies) != 1 {
		t.Fatalf("cfg = %+v", cfg)
	}
	want := []store.Pool{
		{Name: "arm", Scope: "my-org/app", RunnerGroupID: 4, Arch: "arm64", Image: "runner:2", MinRunners: 1, MaxRunners: 1},
		{Name: "linux", Scope: "my-org", RunnerGroupID: 1, Arch: "amd64", Image: "ghcr.io/thoughts-on-things/freelane-runner:sha-abc1234", NanoCPUs: 2e9, MemoryBytes: 4 << 30, MaxRunners: 3},
	}
	if !reflect.DeepEqual(cfg.Pools, want) {
		t.Fatalf("pools = %+v\nwant %+v", cfg.Pools, want)
	}
}

func TestLoadAgentSetup(t *testing.T) {
	cfg, err := Load(env(map[string]string{"FREELANE_AGENT_URL": "https://agents.example.com/"}), noFile, version)
	if err != nil {
		t.Fatal(err)
	}
	want := console.AgentSetup{URL: "https://agents.example.com", Image: "ghcr.io/thoughts-on-things/freelane-agent:sha-abc1234", Downloads: "/usr/share/freelane/agents"}
	if cfg.AgentSetup != want {
		t.Fatalf("agent setup = %+v, want %+v", cfg.AgentSetup, want)
	}
	dev, err := Load(env(nil), noFile, "dev")
	if err == nil || dev.AgentSetup.Image != "" {
		// A dev build has no published images; its pools fail to load without one.
		t.Fatalf("dev build: %+v, %v", dev.AgentSetup, err)
	}
}

func TestLoadReadsThePoolsFile(t *testing.T) {
	var read string
	cfg, err := Load(env(map[string]string{"FREELANE_POOLS_YAML": "", "FREELANE_POOLS_FILE": "/config/pools.yaml"}), func(path string) ([]byte, error) {
		read = path
		return []byte(pools), nil
	}, version)
	if err != nil || read != "/config/pools.yaml" || len(cfg.Pools) != 2 {
		t.Fatalf("read %q: %v", read, err)
	}
	_, err = Load(env(map[string]string{"FREELANE_POOLS_YAML": ""}), noFile, version)
	if err == nil || !strings.Contains(err.Error(), "/etc/freelane/pools.yaml") {
		t.Fatalf("missing file: %v", err)
	}
}

func TestExamplePoolsFileLoads(t *testing.T) {
	cfg, err := Load(env(map[string]string{"FREELANE_POOLS_YAML": "", "FREELANE_POOLS_FILE": "../../examples/self-hosted/pools.yaml"}), os.ReadFile, version)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Pools) != 2 || cfg.Pools[1].Arch != "arm64" || cfg.Workstations == nil || cfg.Workstations.Scope != "my-org" {
		t.Fatalf("pools = %+v, workstations %+v, want an amd64 and an arm64 pool and workstations", cfg.Pools, cfg.Workstations)
	}
}

func TestLoadProxyAndCache(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"FREELANE_AUTH": "proxy", "FREELANE_TRUSTED_PROXIES": "10.0.0.1/8, fd7a::/48 192.0.2.4", "FREELANE_ADMINS": "alice@example.com,bob@example.com",
		"FREELANE_CACHE_S3_ENDPOINT": "https://r2.example.com", "FREELANE_CACHE_S3_BUCKET": "ci", "FREELANE_CACHE_S3_ACCESS_KEY_ID": "a",
		"FREELANE_CACHE_S3_SECRET_ACCESS_KEY": "s", "FREELANE_CACHE_MAX_SIZE": "20g",
	}), noFile, version)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.TrustedProxies) != 3 || cfg.TrustedProxies[0].String() != "10.0.0.0/8" || cfg.TrustedProxies[2].String() != "192.0.2.4/32" ||
		!reflect.DeepEqual(cfg.Admins, []string{"alice@example.com", "bob@example.com"}) || cfg.Cache.Region != "auto" || cfg.CachePrefix != "freelane/" || cfg.CacheMaxSize != 20<<30 {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestLoadRejects(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		want string
	}{
		"no database":           {map[string]string{"FREELANE_DATABASE_URL": ""}, "FREELANE_DATABASE_URL"},
		"plain http":            {map[string]string{"FREELANE_PUBLIC_URL": "http://ci.example.com"}, "https"},
		"public URL with path":  {map[string]string{"FREELANE_PUBLIC_URL": "https://example.com/ci"}, "FREELANE_PUBLIC_URL"},
		"plain http agent URL":  {map[string]string{"FREELANE_AGENT_URL": "http://agents.example.com"}, "FREELANE_AGENT_URL"},
		"no auth":               {map[string]string{"FREELANE_AUTH": ""}, "FREELANE_AUTH"},
		"github without org":    {map[string]string{"FREELANE_GITHUB_ORG": ""}, "FREELANE_GITHUB_ORG"},
		"no trusted proxies":    {map[string]string{"FREELANE_TRUSTED_PROXIES": ""}, "FREELANE_TRUSTED_PROXIES"},
		"bad trusted proxy":     {map[string]string{"FREELANE_TRUSTED_PROXIES": "web"}, "FREELANE_TRUSTED_PROXIES"},
		"github without admins": {map[string]string{"FREELANE_GITHUB_ADMIN_TEAM": ""}, "FREELANE_ADMINS"},
		"proxy without admins":  {map[string]string{"FREELANE_AUTH": "proxy"}, "FREELANE_ADMINS"},
		"half a cache":          {map[string]string{"FREELANE_CACHE_S3_BUCKET": "ci"}, "FREELANE_CACHE_S3_ENDPOINT"},
		"unknown pool field":    {map[string]string{"FREELANE_POOLS_YAML": "pools:\n  a:\n    scope: o\n    max_runners: 1\n    maxrunners: 2\n"}, "maxrunners"},
		"no pools":              {map[string]string{"FREELANE_POOLS_YAML": "pools: {}\n"}, "at least one pool"},
		"bad pool name":         {map[string]string{"FREELANE_POOLS_YAML": "pools:\n  Bad_Name:\n    scope: o\n    max_runners: 1\n"}, "Bad_Name"},
		"bad arch":              {map[string]string{"FREELANE_POOLS_YAML": "pools:\n  a:\n    scope: o\n    arch: x86\n    max_runners: 1\n"}, "arch"},
		"min above max":         {map[string]string{"FREELANE_POOLS_YAML": "pools:\n  a:\n    scope: o\n    min_runners: 2\n    max_runners: 1\n"}, "max_runners"},
		"bad memory":            {map[string]string{"FREELANE_POOLS_YAML": "pools:\n  a:\n    scope: o\n    memory: lots\n    max_runners: 1\n"}, "memory"},
		"workstations scope":    {map[string]string{"FREELANE_POOLS_YAML": "workstations:\n  scope: a b\n"}, "workstations: scope"},
		"workstations enroll":   {map[string]string{"FREELANE_POOLS_YAML": "workstations:\n  scope: o\n  enroll: everyone\n"}, "enroll"},
		"workstations by proxy": {map[string]string{"FREELANE_AUTH": "proxy", "FREELANE_ADMINS": "a", "FREELANE_POOLS_YAML": "workstations:\n  scope: o\n"}, "FREELANE_AUTH=github"},
		"workstations runners":  {map[string]string{"FREELANE_POOLS_YAML": "workstations:\n  scope: o\n  max_runners: -1\n"}, "max_runners"},
	}
	for name, c := range cases {
		_, err := Load(env(c.env), noFile, version)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, c.want)
		}
	}
	if _, err := Load(env(map[string]string{"FREELANE_PUBLIC_URL": "http://localhost:5173"}), noFile, version); err != nil {
		t.Errorf("http on localhost: %v", err)
	}
}

func TestLoadWorkstations(t *testing.T) {
	cases := map[string]struct {
		yaml string
		want store.Workstations
	}{
		"defaults": {"workstations:\n  scope: my-org\n",
			store.Workstations{Scope: "my-org", RunnerGroupID: 1, MaxRunners: 4, Image: RunnerImage(version)}},
		"set": {"workstations:\n  scope: my-org\n  runner_group_id: 3\n  max_runners: 2\n  image: runner:1\n  enroll: admins\n",
			store.Workstations{Scope: "my-org", RunnerGroupID: 3, MaxRunners: 2, Image: "runner:1", AdminsOnly: true}},
	}
	for name, c := range cases {
		cfg, err := Load(env(map[string]string{"FREELANE_POOLS_YAML": c.yaml}), noFile, version)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(cfg.Pools) != 0 || cfg.Workstations == nil || *cfg.Workstations != c.want {
			t.Errorf("%s: pools %v, workstations %+v, want none and %+v", name, cfg.Pools, cfg.Workstations, c.want)
		}
	}
	cfg, err := Load(env(nil), noFile, version)
	if err != nil || cfg.Workstations != nil {
		t.Fatalf("without the block: workstations %+v, err %v", cfg.Workstations, err)
	}
	if _, err := Load(env(map[string]string{"FREELANE_POOLS_YAML": "workstations:\n  scope: o\n"}), noFile, "dev"); err == nil || !strings.Contains(err.Error(), "set image") {
		t.Fatalf("dev build without an image: %v", err)
	}
}

// A build without a version has no runner image of its own to default to,
// and a moving tag such as :latest would never be pulled again.
func TestPoolsNeedAnImageWithoutAVersion(t *testing.T) {
	_, err := Load(env(nil), noFile, "dev")
	if err == nil || !strings.Contains(err.Error(), "pool linux: set image") {
		t.Fatalf("err = %v, want the pool without an image named", err)
	}
	if RunnerImage("sha-abc1234") != "ghcr.io/thoughts-on-things/freelane-runner:sha-abc1234" || RunnerImage("dev") != "" {
		t.Fatalf("RunnerImage = %q, %q", RunnerImage("sha-abc1234"), RunnerImage("dev"))
	}
}

// TestSchemaMatchesPoolFile keeps the JSON schema editors use in step with
// what the control plane reads.
func TestSchemaMatchesPoolFile(t *testing.T) {
	data, err := os.ReadFile("../../schemas/pools.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties struct {
			Pools struct {
				PropertyNames struct {
					Pattern string `json:"pattern"`
				} `json:"propertyNames"`
			} `json:"pools"`
		} `json:"properties"`
		Defs struct {
			Pool         schemaObject `json:"pool"`
			Workstations schemaObject `json:"workstations"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	if got := schema.Properties.Pools.PropertyNames.Pattern; got != protocol.PoolName.String() {
		t.Errorf("schema pool name pattern %q, Go %q", got, protocol.PoolName)
	}
	sameFields(t, "pool", schema.Defs.Pool, reflect.TypeFor[poolSpec]())
	sameFields(t, "workstations", schema.Defs.Workstations, reflect.TypeFor[workstationSpec]())
	var top []string
	for _, f := range reflect.VisibleFields(reflect.TypeFor[poolFile]()) {
		top = append(top, f.Tag.Get("yaml"))
	}
	if !slices.Equal(top, []string{"pools", "workstations"}) {
		t.Fatalf("pools file keys %v: add the new one to the schema and this test", top)
	}
}

type schemaObject struct {
	Properties map[string]json.RawMessage `json:"properties"`
}

func sameFields(t *testing.T, name string, def schemaObject, spec reflect.Type) {
	t.Helper()
	var inSchema, inGo []string
	for field := range def.Properties {
		inSchema = append(inSchema, field)
	}
	for i := range spec.NumField() {
		inGo = append(inGo, spec.Field(i).Tag.Get("yaml"))
	}
	slices.Sort(inSchema)
	slices.Sort(inGo)
	if !slices.Equal(inSchema, inGo) {
		t.Errorf("schema %s has %v, the Go spec %v", name, inSchema, inGo)
	}
}

func TestParseBytes(t *testing.T) {
	for raw, want := range map[string]int64{"512": 512, "64k": 64 << 10, "512m": 512 << 20, "3G": 3 << 30} {
		if got, err := ParseBytes(raw); err != nil || got != want {
			t.Errorf("ParseBytes(%q) = %d, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "0", "-1g", "3x", "g"} {
		if _, err := ParseBytes(raw); err == nil {
			t.Errorf("ParseBytes(%q) succeeded", raw)
		}
	}
}
