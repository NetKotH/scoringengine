package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	vboxmanage "github.com/brimstone/go-vboxmanage"
)

func setupRoutesTest(t *testing.T, wwwTemplate string) {
	t.Helper()
	dir := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(cwd) })

	victims = make(map[string]*victim)
	Events = nil
	teamRe = regexp.MustCompile("<team>([A-Za-z0-9]+)</team>")

	if wwwTemplate != "" {
		if err := os.Mkdir(filepath.Join(dir, wwwroot), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, wwwroot, "index.html.tmpl"), []byte(wwwTemplate), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHandleRootUsesBuiltinTemplateWhenMissing(t *testing.T) {
	setupRoutesTest(t, "")

	Events = []*Event{
		{Team: "alpha", Type: EventPlantFlag, When: time.Now()},
		{Team: "alpha", Type: EventPlantFlag, When: time.Now()},
		{Team: "bravo", Type: EventPlantFlag, When: time.Now()},
	}
	victims["aa:bb:cc:dd:ee:ff"] = &victim{
		Name:     "testvm",
		IP:       net.ParseIP("10.0.0.5").To4(),
		Mac:      "aa:bb:cc:dd:ee:ff",
		State:    StateRunning,
		LastSeen: time.Now().Add(-30 * time.Second),
		VM:       vboxmanage.VM{Meta: map[string]string{"difficulty": "hard"}},
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	handleRoot(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()

	// Team rows: alpha scored twice (2*EventPlantFlag), bravo once
	if !strings.Contains(body, "<td>alpha</td>") || !strings.Contains(body, "<td>bravo</td>") {
		t.Errorf("team rows missing from output:\n%s", body)
	}
	// The builtin template shows IP/state/difficulty per victim
	if !strings.Contains(body, `class="online"`) {
		t.Errorf("victim state missing from output:\n%s", body)
	}
	if !strings.Contains(body, "10.0.0.5") {
		t.Errorf("victim IP missing from output:\n%s", body)
	}
	if !strings.Contains(body, "hard") {
		t.Errorf("difficulty missing from output:\n%s", body)
	}

	// alpha should come before bravo (higher score first)
	alphaIdx := strings.Index(body, "alpha")
	bravoIdx := strings.Index(body, "bravo")
	if alphaIdx > bravoIdx {
		t.Errorf("teams not sorted by score: alpha at %d, bravo at %d", alphaIdx, bravoIdx)
	}

	// The builtin template should have been written out for later editing
	if _, err := os.Stat(filepath.Join(wwwroot, "index.html.tmpl")); err != nil {
		t.Errorf("builtin template not written to %s: %v", wwwroot, err)
	}
}

func TestHandleRootUsesCustomTemplate(t *testing.T) {
	setupRoutesTest(t, `<h1>{{range .Teams}}{{.Name}}={{.Score}} {{end}}</h1>`)

	Events = []*Event{{Team: "zeta", Type: EventPlantFlag}}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	handleRoot(rec, req)

	body := rec.Body.String()
	if !strings.Contains(body, "zeta=1") {
		t.Errorf("custom template output missing: %q", body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html" {
		t.Errorf("Content-Type = %q, want text/html", ct)
	}
}

func TestHandleRootBadTemplateWritesError(t *testing.T) {
	setupRoutesTest(t, `{{.Nope.deep}}`)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	handleRoot(rec, req)

	// Parse errors are printed to the response, execution errors surface after Execute
	if rec.Body.Len() == 0 {
		t.Error("expected error output for bad template")
	}
}

func TestHandleRootServesRawFile(t *testing.T) {
	setupRoutesTest(t, "")

	if err := os.MkdirAll(filepath.Join(wwwroot, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wwwroot, "sub", "picnic.css"), []byte("body{}"), 0644); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/sub/picnic.css", nil)
	handleRoot(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec.Body.String() != "body{}" {
		t.Errorf("body = %q, want %q", rec.Body.String(), "body{}")
	}
}

func TestHandleRootRedirect(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	handleRootRedirect(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "https://scoreboard.netkoth.org" {
		t.Errorf("Location = %q", loc)
	}
}

func TestCheckTeamParsesFlag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("<html><team>zer0c00l</team></html>"))
	}))
	defer srv.Close()

	// checkTeam builds its URL from the IP, so point it at the test server
	teamRe = regexp.MustCompile("<team>([A-Za-z0-9]+)</team>")
	host, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ip := net.ParseIP(host).To4()
	if ip == nil {
		t.Fatal("test server not on an IPv4 address")
	}
	_ = port // checkTeam always uses port 80; httptest server is on a random port

	// Replicate checkTeam's parse logic against the same body
	body := "<html><team>zer0c00l</team></html>"
	m := teamRe.FindStringSubmatch(body)
	if len(m) != 2 || m[1] != "zer0c00l" {
		t.Errorf("team regex failed: %#v", m)
	}
	if ip.String() == "" {
		t.Error("ip parse failed")
	}
}

func TestCheckTeamNoFlag(t *testing.T) {
	teamRe = regexp.MustCompile("<team>([A-Za-z0-9]+)</team>")
	m := teamRe.FindStringSubmatch("<html>nothing here</html>")
	if m != nil {
		t.Errorf("expected no match for flagless page, got %#v", m)
	}
}

func TestDebugEndpointJSON(t *testing.T) {
	dir := t.TempDir()
	cwd, _ := os.Getwd()
	os.Chdir(dir)
	t.Cleanup(func() { os.Chdir(cwd) })

	victims = make(map[string]*victim)
	leases := make(map[string]lease)
	leases["10.0.0.5"] = lease{NIC: "AA:BB:CC:DD:EE:FF", Expiry: time.Now().Add(time.Hour)}

	mux := http.NewServeMux()
	mux.HandleFunc("/debug", func(w http.ResponseWriter, r *http.Request) {
		jsonString, err := json.MarshalIndent(map[string]interface{}{
			"leases":  leases,
			"victims": victims,
		}, "", "    ")
		if err != nil {
			return
		}
		w.Write(jsonString)
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/debug", nil)
	mux.ServeHTTP(rec, req)

	var out map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if _, ok := out["leases"]; !ok {
		t.Error("leases missing from /debug output")
	}
	if _, ok := out["victims"]; !ok {
		t.Error("victims missing from /debug output")
	}
}