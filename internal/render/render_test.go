package render

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/karthickprabakaran/devmap/internal/model"
	"github.com/karthickprabakaran/devmap/internal/topology"
)

// stack builds a small but complete topology: a frontend that only points at
// the API through configuration, an API observed talking to a database, and a
// system daemon that DevMap cannot identify.
func stack() *model.Snapshot {
	web := model.Service{
		ID: "svc:host:18450", Name: "web", Type: model.ServiceFrontend, Framework: "next.js",
		Confidence: 0.96, Source: model.SourceHost, Application: "shop", Project: "web",
		Process:   &model.Process{PID: 18450, Name: "node", Command: "next dev", Runtime: model.RuntimeNode},
		Endpoints: []model.Endpoint{{Protocol: model.ProtocolTCP, Address: "127.0.0.1", Port: 3000}},
		Dependencies: []model.Dependency{{
			Target: "svc:host:18292", TargetName: "api", Protocol: "http", Confidence: 0.82,
			Evidence: []model.Evidence{model.Configured("env", "NEXT_PUBLIC_API_URL=http://localhost:8080", 0.82)},
		}},
		Evidence: []model.Evidence{model.Configured("manifest", "package.json declares next", 0.9)},
	}
	api := model.Service{
		ID: "svc:host:18292", Name: "api", Type: model.ServiceBackend, Framework: "express",
		Confidence: 0.96, Source: model.SourceHost, Application: "shop", Project: "api",
		Process:   &model.Process{PID: 18292, Name: "node", Command: "node server.js", User: "dev", StartTime: time.Unix(1700000000, 0)},
		Endpoints: []model.Endpoint{{Protocol: model.ProtocolTCP, Address: "127.0.0.1", Port: 8080}},
		Dependencies: []model.Dependency{{
			Target: "svc:docker:shop-postgres", TargetName: "postgres", Protocol: "postgresql", Confidence: 0.99,
			Evidence: []model.Evidence{model.Observed("connection", "tcp connection to 127.0.0.1:5432", 0.95)},
		}},
		Evidence: []model.Evidence{model.Observed("socket", "listening on 127.0.0.1:8080", 0.99)},
	}
	postgres := model.Service{
		ID: "svc:docker:shop-postgres", Name: "postgres", Type: model.ServiceDatabase, Framework: "postgresql",
		Confidence: 0.97, Source: model.SourceContainer,
		Container: &model.Container{
			ID: "93ab5f0c1d2e3f4a", Name: "shop-postgres", Image: "postgres:16", State: "running",
			Status: "Up 2 hours", PID: 28391, Networks: []string{"shop_default"},
			Ports:  []model.PortMapping{{HostPort: 5432, ContainerPort: 5432, Protocol: model.ProtocolTCP}},
			Labels: map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": "postgres"},
			Env:    map[string]string{"POSTGRES_PASSWORD": "hunter2"},
		},
		Endpoints: []model.Endpoint{{Protocol: model.ProtocolTCP, Address: "*", Port: 5432}},
		Evidence:  []model.Evidence{model.Observed("image", "official postgres image", 0.97)},
	}
	daemon := model.Service{
		ID: "svc:host:581", Name: "rapportd", Type: model.ServiceUnknown, Source: model.SourceHost,
		Process:   &model.Process{PID: 581, Name: "rapportd"},
		Endpoints: []model.Endpoint{{Protocol: model.ProtocolTCP, Address: "*", Port: 3722}},
	}

	snap := &model.Snapshot{
		Version: model.SchemaVersion, GeneratedAt: time.Unix(1700000000, 0),
		Host: "laptop", Platform: "darwin/arm64",
		Services: []model.Service{web, api, postgres, daemon},
		Providers: []model.ProviderStatus{
			{Name: "processes", Available: true, Count: 840},
			{Name: "ports", Available: true, Count: 28},
			{Name: "docker", Available: false, Reason: "no container runtime socket found"},
		},
	}
	topology.Build(snap)
	return snap
}

func renderTo(t *testing.T, fn func(*Terminal) error) string {
	t.Helper()
	var buf bytes.Buffer
	term := &Terminal{Out: &buf, Style: Plain()}
	if err := fn(term); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestOverviewGroupsByRole(t *testing.T) {
	out := renderTo(t, func(term *Terminal) error { return term.Overview(stack()) })

	for _, want := range []string{"APPLICATIONS", "shop", "web", "api", "INFRASTRUCTURE", "postgres"} {
		if !strings.Contains(out, want) {
			t.Errorf("overview is missing %q:\n%s", want, out)
		}
	}
	// The unidentified daemon is counted, not listed, unless asked for.
	if strings.Contains(out, "rapportd") {
		t.Errorf("the unidentified daemon was listed by default:\n%s", out)
	}
	if !strings.Contains(out, "1 process listening with no identifiable project") {
		t.Errorf("the unidentified daemon was not accounted for:\n%s", out)
	}
	// An unavailable provider must never be silent.
	if !strings.Contains(out, "no container runtime socket found") {
		t.Errorf("the unavailable provider was not reported:\n%s", out)
	}
}

func TestOverviewWithAllListsEverything(t *testing.T) {
	var buf bytes.Buffer
	term := &Terminal{Out: &buf, Style: Plain(), ShowAll: true}
	if err := term.Overview(stack()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "rapportd") {
		t.Errorf("--all did not list the unidentified daemon:\n%s", buf.String())
	}
}

func TestPortsListsEveryEndpoint(t *testing.T) {
	out := renderTo(t, func(term *Terminal) error { return term.Ports(stack()) })
	for _, want := range []string{"3000", "8080", "5432", "3722", "shop-postgres"} {
		if !strings.Contains(out, want) {
			t.Errorf("ports output is missing %q:\n%s", want, out)
		}
	}
	// Ports must be listed in ascending order.
	if i, j := strings.Index(out, "3000"), strings.Index(out, "8080"); i > j {
		t.Errorf("ports are not sorted:\n%s", out)
	}
}

func TestWhyExplainsAnOccupiedPort(t *testing.T) {
	out := renderTo(t, func(term *Terminal) error { return term.Why(stack(), 8080) })
	for _, want := range []string{"Port 8080 is occupied", "18292", "node server.js", "backend (express)", "TO FREE THE PORT", "kill 18292"} {
		if !strings.Contains(out, want) {
			t.Errorf("why output is missing %q:\n%s", want, out)
		}
	}
	// Stopping the API breaks the frontend, and the user should know.
	if !strings.Contains(out, "STOPPING IT AFFECTS") || !strings.Contains(out, "web") {
		t.Errorf("dependents were not reported:\n%s", out)
	}
}

// Killing the host process of a container is the wrong advice: the runtime
// would restart it.
func TestWhySuggestsStoppingTheContainer(t *testing.T) {
	out := renderTo(t, func(term *Terminal) error { return term.Why(stack(), 5432) })
	if !strings.Contains(out, "docker stop shop-postgres") {
		t.Errorf("why did not suggest stopping the container:\n%s", out)
	}
	if strings.Contains(out, "kill 28391") {
		t.Errorf("why suggested killing a container's host process:\n%s", out)
	}
}

func TestWhyOnFreePort(t *testing.T) {
	out := renderTo(t, func(term *Terminal) error { return term.Why(stack(), 9999) })
	if !strings.Contains(out, "Port 9999 is free") {
		t.Errorf("why output = %s", out)
	}
}

func TestInspectShowsEvidenceAndRedactsSecrets(t *testing.T) {
	snap := stack()
	svc := snap.Service("svc:docker:shop-postgres")
	var buf bytes.Buffer
	term := &Terminal{Out: &buf, Style: Plain(), Verbose: true}
	if err := term.Inspect(snap, svc, 5432); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"postgres:16", "shop-postgres", "official postgres image", "host :5432 -> container :5432", "shop_default"} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect output is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "hunter2") {
		t.Fatalf("a password reached the terminal:\n%s", out)
	}
}

func TestGraphDrawsFromRoots(t *testing.T) {
	out := renderTo(t, func(term *Terminal) error { return term.Graph(stack()) })
	// The frontend depends on nothing else, so the tree starts there.
	web := strings.Index(out, "web")
	api := strings.Index(out, "api")
	postgres := strings.Index(out, "postgres")
	if web < 0 || api < 0 || postgres < 0 {
		t.Fatalf("graph is missing services:\n%s", out)
	}
	if web >= api || api >= postgres {
		t.Errorf("graph is not ordered from roots downward:\n%s", out)
	}
}

func TestJSONContract(t *testing.T) {
	var buf bytes.Buffer
	if err := JSON(&buf, stack(), JSONOptions{Indent: true, Graph: true}); err != nil {
		t.Fatal(err)
	}
	var doc Document
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != model.SchemaVersion {
		t.Errorf("Version = %q", doc.Version)
	}
	if doc.Summary.Services != 4 || doc.Summary.Dependencies != 2 || doc.Summary.Containers != 1 {
		t.Errorf("Summary = %+v", doc.Summary)
	}
	if doc.Graph == nil || len(doc.Graph.Nodes) == 0 || len(doc.Graph.Edges) == 0 {
		t.Error("the graph was not included")
	}
	// Environments hold credentials and must never be serialized.
	if strings.Contains(buf.String(), "hunter2") || strings.Contains(buf.String(), "POSTGRES_PASSWORD") {
		t.Fatal("an environment variable reached the JSON output")
	}
}

func TestJSONIsStableAcrossRuns(t *testing.T) {
	snap := stack()
	var first, second bytes.Buffer
	if err := JSON(&first, snap, JSONOptions{Indent: true, Graph: true}); err != nil {
		t.Fatal(err)
	}
	if err := JSON(&second, snap, JSONOptions{Indent: true, Graph: true}); err != nil {
		t.Fatal(err)
	}
	if first.String() != second.String() {
		t.Error("JSON output is not deterministic")
	}
}

func TestMermaidMarksUnobservedEdges(t *testing.T) {
	var buf bytes.Buffer
	if err := Mermaid(&buf, stack(), DiagramOptions{}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.HasPrefix(out, "flowchart LR") {
		t.Errorf("mermaid output = %s", out)
	}
	// The frontend relationship is configured only, so it is drawn dashed.
	if !strings.Contains(out, "-.->|http 82%|") {
		t.Errorf("a configured-only edge was drawn as observed:\n%s", out)
	}
	if !strings.Contains(out, "-->|postgresql 99%|") {
		t.Errorf("an observed edge was drawn as inferred:\n%s", out)
	}
	if strings.Contains(out, "rapportd") {
		t.Errorf("an unidentified daemon was drawn into the architecture:\n%s", out)
	}
	if !strings.Contains(out, `subgraph app_shop["shop"]`) {
		t.Errorf("services were not grouped by application:\n%s", out)
	}
}

func TestDotEscapesLabels(t *testing.T) {
	var buf bytes.Buffer
	if err := Dot(&buf, stack(), DiagramOptions{}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, "digraph devmap {") {
		t.Errorf("dot output = %s", out)
	}
	// DOT reads \n inside a quoted label as a line break; a literal backslash
	// would render as inert text.
	if !strings.Contains(out, `label="api\n:8080\nexpress"`) {
		t.Errorf("label escaping is wrong:\n%s", out)
	}
	if !strings.Contains(out, "shape=cylinder") {
		t.Errorf("the database was not drawn as a store:\n%s", out)
	}
}

// Confidence approaches certainty but must never be printed as certainty.
func TestFormatConfidenceNeverShowsCertainty(t *testing.T) {
	if got := formatConfidence(0.9999); got != "99%" {
		t.Errorf("formatConfidence(0.9999) = %q, want 99%%", got)
	}
	if got := formatConfidence(1); got != "100%" {
		t.Errorf("formatConfidence(1) = %q", got)
	}
	if got := formatConfidence(0.82); got != "82%" {
		t.Errorf("formatConfidence(0.82) = %q", got)
	}
}

// Colour must never break column alignment, and must never appear in a pipe.
func TestStyleWidthIgnoresEscapes(t *testing.T) {
	colored := &Style{Color: true}
	if got := visibleWidth(colored.Bold("abc")); got != 3 {
		t.Errorf("visibleWidth() = %d, want 3", got)
	}
	if got := Plain().Bold("abc"); got != "abc" {
		t.Errorf("plain style added decoration: %q", got)
	}
}

func TestShortenPath(t *testing.T) {
	cases := []struct {
		in   string
		max  int
		want string
	}{
		{"/a/b", 46, "/a/b"},
		{"~/projects/shop/api", 46, "~/projects/shop/api"},
		{"/private/tmp/session-dir/scratchpad/shop", 25, "/…/scratchpad/shop"},
	}
	for _, c := range cases {
		if got := shortenPath(c.in, c.max); got != c.want {
			t.Errorf("shortenPath(%q, %d) = %q, want %q", c.in, c.max, got, c.want)
		}
	}
}
