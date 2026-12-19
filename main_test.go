package main

import (
	"net"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

func parseTestIP(t *testing.T, s string) net.IP {
	t.Helper()
	ip := net.ParseIP(s)
	if ip == nil {
		t.Fatalf("invalid IP %q", s)
	}
	return ip
}

func TestByScoreSortsDescending(t *testing.T) {
	scores := ByScore{
		{Name: "middle", Score: 50},
		{Name: "top", Score: 100},
		{Name: "bottom", Score: 10},
	}
	sort.Sort(scores)

	want := []string{"top", "middle", "bottom"}
	for i, name := range want {
		if scores[i].Name != name {
			t.Errorf("position %d: got %q, want %q", i, scores[i].Name, name)
		}
	}
}

func TestByIPSortsByIPStringDescending(t *testing.T) {
	vs := []victim{
		{IP: parseTestIP(t, "10.0.0.2")},
		{IP: parseTestIP(t, "10.0.0.10")},
		{IP: parseTestIP(t, "10.0.0.1")},
	}
	sort.Sort(ByIP(vs))

	// ByIP compares IP strings, so "10.0.0.2" sorts above "10.0.0.10"
	want := []string{"10.0.0.2", "10.0.0.10", "10.0.0.1"}
	for i, wantIP := range want {
		if got := vs[i].IP.String(); got != wantIP {
			t.Errorf("position %d: got %s, want %s", i, got, wantIP)
		}
	}
}

func TestSaveAndLoadEventsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(cwd) })

	Events = []*Event{
		{Team: "alpha", Type: EventPlantFlag, Victim: "0", When: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
		{Team: "bravo", Type: EventPlantFlag, Victim: "1", When: time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC)},
	}

	saveEvents()

	data, err := os.ReadFile(filepath.Join(dir, "events.json"))
	if err != nil {
		t.Fatalf("events.json not written: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("events.json is empty")
	}

	Events = nil
	loadEvents()

	if len(Events) != 2 {
		t.Fatalf("loaded %d events, want 2", len(Events))
	}
	if Events[0].Team != "alpha" || Events[1].Team != "bravo" {
		t.Errorf("team order changed: got %q then %q", Events[0].Team, Events[1].Team)
	}
	if Events[0].Victim != "0" || Events[1].Victim != "1" {
		t.Errorf("victim order changed: got %q then %q", Events[0].Victim, Events[1].Victim)
	}
}

func TestLoadEventsMissingFileKeepsEvents(t *testing.T) {
	dir := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(cwd) })

	// No events.json exists in dir
	original := []*Event{{Team: "alpha", Type: EventPlantFlag}}
	Events = original

	loadEvents()

	if len(Events) != 1 || Events[0] != original[0] {
		t.Errorf("events were modified: got %#v", Events)
	}
}