package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNCSIOnline(t *testing.T) {
	cases := []struct {
		path string
		body string
	}{
		{"/nis.txt", "Microsoft NCSI"},
		{"/probe.txt", "Microsoft NCSI"},
		{"/hotspot/detecthtml.txt", "Kindly registered"},
		{"/warm_html.html", "Kindly registered"},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", c.path, nil)
		handleNCSI(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", c.path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), c.body) {
			t.Errorf("%s: body %q missing %q", c.path, rec.Body.String(), c.body)
		}
	}
}

func TestChromeConnectivity(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/generate_204", nil)
	handleChromeConnectivity(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Errorf("/generate_204: status = %d, want 204", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("/generate_204: body = %q, want empty", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/gen_204?atyp=i&test=1", nil)
	handleChromeConnectivity(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("/gen_204: status = %d, want 200", rec.Code)
	}
}

func TestAppleCNA(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/hotspot-hotspot-list", nil)
	handleAppleCNA(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204", rec.Code)
	}
}

func TestCaptivePortalHelper(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/http/pcaptive_portal.txt", nil)
	handleCaptivePortal(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if strings.TrimSpace(rec.Body.String()) != "1" {
		t.Errorf("body = %q, want 1", rec.Body.String())
	}
}

func TestHotspotMuxRoutesAndFallthrough(t *testing.T) {
	setupRoutesTest(t, "")

	Events = []*Event{{Team: "alpha", Type: EventPlantFlag}}
	mux := newHotspotMux(handleRoot)

	cases := []struct {
		path   string
		status int
		want   string
	}{
		{"/nis.txt", http.StatusOK, "Microsoft NCSI"},
		{"/probe.txt", http.StatusOK, "Microsoft NCSI"},
		{"/hotspot/detecthtml.txt", http.StatusOK, "Kindly registered"},
		{"/warm_html.html", http.StatusOK, "Kindly registered"},
		{"/hotspot-hotspot-list", http.StatusNoContent, ""},
		{"/generate_204", http.StatusNoContent, ""},
		{"/gen_204", http.StatusOK, "OK"},
		{"/http/pcaptive_portal.txt", http.StatusOK, "1"},
		{"/favicon.ico", http.StatusOK, "<svg"},
		{"/", http.StatusOK, "alpha"},           // falls through to scoreboard
		{"/index.html", http.StatusOK, "alpha"}, // and to the template
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", c.path, nil)
		mux.ServeHTTP(rec, req)
		if rec.Code != c.status {
			t.Errorf("%s: status = %d, want %d", c.path, rec.Code, c.status)
			continue
		}
		if c.want != "" && !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s: body missing %q", c.path, c.want)
		}
	}
}
