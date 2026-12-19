package main

import (
	"crypto/tls"
	"net"
	"strings"
	"testing"
	"time"

	dhcp "github.com/krolaw/dhcp4"
	"github.com/miekg/dns"
)

type dnsTestWriter struct {
	msg *dns.Msg
}

func (w *dnsTestWriter) LocalAddr() net.Addr       { return &net.UDPAddr{} }
func (w *dnsTestWriter) RemoteAddr() net.Addr      { return &net.UDPAddr{} }
func (w *dnsTestWriter) WriteMsg(m *dns.Msg) error { w.msg = m; return nil }
func (w *dnsTestWriter) Write([]byte) (int, error) { return 0, nil }
func (w *dnsTestWriter) Close() error              { return nil }
func (w *dnsTestWriter) TsigStatus() error         { return nil }
func (w *dnsTestWriter) TsigTimersOnly(bool)       {}
func (w *dnsTestWriter) Hijack()                   {}

func newDNSTestMsg(t *testing.T, name string, qtype uint16) *dns.Msg {
	t.Helper()
	m := new(dns.Msg)
	m.SetQuestion(name, qtype)
	return m
}

func TestServeDNSReturnsBridgeIPForA(t *testing.T) {
	bridgeIP = net.ParseIP("10.0.0.1").To4()
	h := &dnshandler{}
	w := &dnsTestWriter{}

	req := newDNSTestMsg(t, "example.com.", dns.TypeA)
	h.ServeDNS(w, req)

	if w.msg == nil {
		t.Fatal("no reply written")
	}
	if len(w.msg.Answer) != 1 {
		t.Fatalf("got %d answers, want 1", len(w.msg.Answer))
	}
	a, ok := w.msg.Answer[0].(*dns.A)
	if !ok {
		t.Fatalf("answer is %T, want *dns.A", w.msg.Answer[0])
	}
	if !a.A.Equal(bridgeIP) {
		t.Errorf("answer IP = %s, want %s", a.A, bridgeIP)
	}
	if !w.msg.Authoritative {
		t.Error("reply not marked authoritative")
	}
}

func TestServeDNSSupportsAAAAWithEmptyAnswer(t *testing.T) {
	bridgeIP = net.ParseIP("10.0.0.1").To4()
	h := &dnshandler{}
	w := &dnsTestWriter{}

	req := newDNSTestMsg(t, "example.com.", dns.TypeAAAA)
	h.ServeDNS(w, req)

	if w.msg == nil {
		t.Fatal("no reply written")
	}
	if len(w.msg.Answer) != 0 {
		t.Errorf("got %d answers for AAAA, want 0", len(w.msg.Answer))
	}
}

func newTestDHCPPacket(t *testing.T, mac string) dhcp.Packet {
	t.Helper()
	hw, err := net.ParseMAC(mac)
	if err != nil {
		t.Fatalf("bad MAC %q: %v", mac, err)
	}
	return dhcp.RequestPacket(dhcp.Discover, hw, net.IPv4zero, []byte{1, 2, 3, 4}, false, nil)
}

func newTestDHCPHandler() *DHCPHandler {
	return &DHCPHandler{
		ip:              net.ParseIP("10.0.0.1").To4(),
		start:           net.ParseIP("10.0.0.10").To4(),
		leaseRange:      10,
		leaseDuration:   time.Hour,
		leases:          make(map[string]lease),
		allowNonVictims: true,
		options: dhcp.Options{
			dhcp.OptionSubnetMask: []byte{255, 255, 255, 0},
		},
	}
}

func TestDHCPDiscoverAssignsFreeIPAndLease(t *testing.T) {
	victims = make(map[string]*victim)
	scoreinterval = time.Minute
	h := newTestDHCPHandler()

	p := newTestDHCPPacket(t, "aa:bb:cc:dd:ee:01")
	resp := h.ServeDHCP(p, dhcp.Discover, dhcp.Options{})

	if resp == nil {
		t.Fatal("nil reply to Discover")
	}
	if resp.YIAddr().Equal(net.IPv4zero) {
		t.Error("no IP offered (YIAddr is zero)")
	}
	if len(h.leases) != 1 {
		t.Errorf("got %d leases, want 1", len(h.leases))
	}
}

func TestDHCPDiscoverNonVictimWithoutAllowNonVictims(t *testing.T) {
	victims = make(map[string]*victim)
	scoreinterval = time.Minute
	h := newTestDHCPHandler()
	h.allowNonVictims = false

	p := newTestDHCPPacket(t, "aa:bb:cc:dd:ee:04")
	resp := h.ServeDHCP(p, dhcp.Discover, dhcp.Options{})

	if resp != nil {
		t.Errorf("reply = %#v, want nil when allowNonVictims is false", resp)
	}
	if len(h.leases) != 0 {
		t.Errorf("got %d leases, want 0", len(h.leases))
	}
}

func TestDHCPDiscoverMatchesVictimIP(t *testing.T) {
	victims = make(map[string]*victim)
	victims["aa:bb:cc:dd:ee:02"] = &victim{
		Mac:   "AA:BB:CC:DD:EE:02",
		IP:    net.ParseIP("10.0.0.50").To4(),
		State: StateOffline,
	}
	h := newTestDHCPHandler()

	p := newTestDHCPPacket(t, "aa:bb:cc:dd:ee:02")
	resp := h.ServeDHCP(p, dhcp.Discover, dhcp.Options{})

	if resp == nil {
		t.Fatal("nil reply to Discover")
	}
	if got := resp.YIAddr().String(); got != "10.0.0.50" {
		t.Errorf("offered IP = %s, want 10.0.0.50", got)
	}
	if victims["aa:bb:cc:dd:ee:02"].State != StateRunning {
		t.Errorf("victim state = %q, want %q", victims["aa:bb:cc:dd:ee:02"].State, StateRunning)
	}
}

func TestDHCPRequestForOtherServerIgnored(t *testing.T) {
	victims = make(map[string]*victim)
	h := newTestDHCPHandler()

	p := newTestDHCPPacket(t, "aa:bb:cc:dd:ee:03")
	opts := dhcp.Options{
		dhcp.OptionServerIdentifier: []byte(net.ParseIP("10.9.9.9").To4()),
	}
	resp := h.ServeDHCP(p, dhcp.Request, opts)
	if resp != nil {
		t.Errorf("reply = %#v, want nil for another server's request", resp)
	}
}

// Regression: non-victims used to be offered IPs that victims already owned
// (the ".51 collision"), because findFree only skipped leases, never victims.
func TestFindFreeSkipsVictimIPs(t *testing.T) {
	victims = make(map[string]*victim)
	victims["aa:bb:cc:dd:ee:10"] = &victim{
		Mac: "AA:BB:CC:DD:EE:10",
		IP:  net.ParseIP("10.0.0.20").To4(),
	}
	victims["aa:bb:cc:dd:ee:11"] = &victim{
		Mac: "AA:BB:CC:DD:EE:11",
		IP:  net.ParseIP("10.0.0.19").To4(),
	}
	h := newTestDHCPHandler() // start 10.0.0.10, leaseRange 10 -> top is 10.0.0.20

	got := h.findFree("aa:bb:cc:dd:ee:99")
	if got == nil {
		t.Fatal("findFree returned nil")
	}
	if got.String() != "10.0.0.18" {
		t.Errorf("findFree offered %s, want 10.0.0.18 (skipping victim IPs .19 and .20)", got)
	}
}

// A non-victim Request for an IP a victim owns must not be ACKed.
func TestDHCPRequestNonVictimRejectsVictimIP(t *testing.T) {
	victims = make(map[string]*victim)
	victims["aa:bb:cc:dd:ee:10"] = &victim{
		Mac: "AA:BB:CC:DD:EE:10",
		IP:  net.ParseIP("10.0.0.20").To4(),
	}
	h := newTestDHCPHandler()

	p := dhcp.RequestPacket(dhcp.Request, mustParseMAC(t, "aa:bb:cc:dd:ee:99"),
		net.IPv4zero, []byte{1, 2, 3, 4}, false,
		[]dhcp.Option{
			{Code: dhcp.OptionRequestedIPAddress, Value: []byte{10, 0, 0, 20}},
		})
	resp := h.ServeDHCP(p, dhcp.Request, p.ParseOptions())
	if resp != nil {
		t.Errorf("reply = %#v, want nil when the IP belongs to a victim", resp)
	}
}

// A non-victim Request inside the lease range but not owned by any victim is ACKed.
func TestDHCPRequestNonVictimACKsFreeIP(t *testing.T) {
	victims = make(map[string]*victim)
	h := newTestDHCPHandler()

	p := dhcp.RequestPacket(dhcp.Request, mustParseMAC(t, "aa:bb:cc:dd:ee:99"),
		net.IPv4zero, []byte{1, 2, 3, 4}, false,
		[]dhcp.Option{
			{Code: dhcp.OptionRequestedIPAddress, Value: []byte{10, 0, 0, 15}},
		})
	resp := h.ServeDHCP(p, dhcp.Request, p.ParseOptions())
	if resp == nil {
		t.Fatal("nil reply for a free in-range IP")
	}
	if resp.YIAddr().String() != "10.0.0.15" {
		t.Errorf("ACKed IP = %s, want 10.0.0.15", resp.YIAddr())
	}
	if l, ok := h.leases["10.0.0.15"]; !ok || l.NIC != "aa:bb:cc:dd:ee:99" {
		t.Errorf("lease not recorded: %#v", h.leases)
	}
}

// Request with the requested-IP option omitted falls back to CIAddr and
// still gets a lease from the free range.
func TestDHCPRequestFallsBackToCIAddr(t *testing.T) {
	victims = make(map[string]*victim)
	h := newTestDHCPHandler()

	p := dhcp.RequestPacket(dhcp.Request, mustParseMAC(t, "aa:bb:cc:dd:ee:05"),
		net.ParseIP("10.0.0.15").To4(), []byte{1, 2, 3, 4}, false, nil)
	opts := dhcp.Options{
		dhcp.OptionParameterRequestList: []byte{1},
	}
	resp := h.ServeDHCP(p, dhcp.Request, opts)

	if resp == nil {
		t.Fatal("nil reply to Request")
	}
	if got := resp.YIAddr().String(); got != "10.0.0.15" {
		t.Errorf("acked IP = %s, want 10.0.0.15", got)
	}
	l, ok := h.leases["10.0.0.15"]
	if !ok {
		t.Fatalf("no lease recorded for 10.0.0.15, leases = %#v", h.leases)
	}
	if !strings.EqualFold(l.NIC, "aa:bb:cc:dd:ee:05") {
		t.Errorf("lease NIC = %s, want aa:bb:cc:dd:ee:05", l.NIC)
	}
}

func mustParseMAC(t *testing.T, s string) net.HardwareAddr {
	t.Helper()
	hw, err := net.ParseMAC(s)
	if err != nil {
		t.Fatalf("bad MAC %q: %v", s, err)
	}
	return hw
}

func TestSetupTLSFromGeneratedCerts(t *testing.T) {
	cfg := setupTLS()
	if cfg == nil {
		t.Fatal("setupTLS returned nil")
	}
	if len(cfg.Certificates) != 1 {
		t.Fatalf("got %d certificates, want 1", len(cfg.Certificates))
	}
	leaf := cfg.Certificates[0].Leaf
	if leaf == nil {
		t.Fatal("certificate has no leaf")
	}
	if leaf.Subject.CommonName != "scoreboard.netkoth.org" {
		t.Errorf("common name = %q, want scoreboard.netkoth.org", leaf.Subject.CommonName)
	}
	if cfg.MinVersion != tls.VersionTLS12 {
		t.Errorf("MinVersion = %#x, want TLS1.2", cfg.MinVersion)
	}
}
