package main

import (
	"fmt"
	"net/http"
)

// Captive portal / connectivity-check routes so that devices whose DNS all
// points at the bridge see a reachable "internet" and report online instead
// of flipping into captive-portal mode. Anything not matched by the more
// specific routes falls through to handleRoot's raw file server and then to
// the scoreboard template.

// NCSI (Windows). The probe sends exactly one GET; everything else in the
// NCSI family must answer quickly with small canned bodies.
// https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-ncsi/
func handleNCSI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	switch r.URL.Path {
	case "/nis.txt":
		// Online when the body is exactly "Microsoft NCSI"
		fmt.Fprint(w, "Microsoft NCSI")
	case "/probe.txt":
		fmt.Fprint(w, "Microsoft NCSI")
	default:
		// /hotspot/detecthtml.txt, /warm_html.html, etc.
		fmt.Fprint(w, "<HTML><HEAD><TITLE>Kindly registered</TITLE></HEAD><BODY>Online</BODY></HTML>")
	}
}

// Android/Chrome connectivity check. Chrome treats any 204 with this exact
// body as "no internet"; anything else counts as online.
// https://developer.chrome.com/blog/captive-portal/
func handleChromeConnectivity(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/generate_204" {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// /gen_204 (telemetry beacon), /library/..., anything else under this prefix
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "OK")
}

// Apple/CaptiveNetworkAssistant. The probe wants a 204 with an empty body
// for /hotspot-hotspot-list; failure modes (CaptiveNetworkSupport) just need
// to resolve.
func handleAppleCNA(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusNoContent)
}

// Firefox/captive portal helper, also used by some Android builds.
func handleCaptivePortal(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	switch r.URL.Path {
	case "/http/pcaptive_portal.txt":
		fmt.Fprint(w, "1")
	default:
		fmt.Fprint(w, "1")
	}
}

// A tiny favicon so browser tabs don't log a 404 for every check.
func handleFavicon(w http.ResponseWriter, r *http.Request) {
	const svg = "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 16 16\"><circle cx=\"8\" cy=\"8\" r=\"7\" fill=\"#0074d9\"/></svg>"
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "max-age=3600")
	fmt.Fprint(w, svg)
}

// newHotspotMux wires the hotspot probes plus the scoreboard routes.
func newHotspotMux(rootHandler http.HandlerFunc) *http.ServeMux {
	mux := http.NewServeMux()

	// NCSI (Windows)
	mux.HandleFunc("/nis.txt", handleNCSI)
	mux.HandleFunc("/probe.txt", handleNCSI)
	mux.HandleFunc("/hotspot/", handleNCSI)
	mux.HandleFunc("/warm_html.html", handleNCSI)

	// Apple captive network assistant
	mux.HandleFunc("/hotspot-hotspot-list", handleAppleCNA)
	mux.HandleFunc("/library/", handleAppleCNA)

	// Chrome/Android connectivity
	mux.HandleFunc("/generate_204", handleChromeConnectivity)
	mux.HandleFunc("/gen_204", handleChromeConnectivity)

	// Firefox / generic captive portal helper
	mux.HandleFunc("/http/pcaptive_portal.txt", handleCaptivePortal)

	// Browsers hammer this on every connectivity check
	mux.HandleFunc("/favicon.ico", handleFavicon)

	// Fallthrough: scoreboard (https server) or redirect (http server)
	mux.HandleFunc("/", rootHandler)
	return mux
}
