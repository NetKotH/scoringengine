package main

import (
	"log"
	"net"
	"os"
	"strings"
	"time"

	dhcp "github.com/krolaw/dhcp4"
	"github.com/mostlygeek/arp"
)

type lease struct {
	NIC    string
	Expiry time.Time // When the lease expires
}

type DHCPHandler struct {
	ip              net.IP           // Server IP to use
	options         dhcp.Options     // Options to send to DHCP Clients
	start           net.IP           // Start of IP range to distribute
	leaseRange      int              // Number of IPs to distribute (starting from start)
	leaseDuration   time.Duration    // Lease period
	leases          map[string]lease // Map to keep track of leases
	allowNonVictims bool             // Also hand out leases to non-victim clients
}

func (h *DHCPHandler) ServeDHCP(p dhcp.Packet, msgType dhcp.MessageType, options dhcp.Options) (d dhcp.Packet) {
	nic := strings.ToUpper(p.CHAddr().String())
	logger := log.New(os.Stderr, "[dhcp] ["+nic+"] ", log.LstdFlags)
	var vip *net.IP
	// Update victim table
	victimsMu.Lock()
	for id, VM := range victims {
		if VM.Mac == nic {
			vip = &VM.IP
			victims[id].LastSeen = time.Now()
			if victims[id].State == StateOffline {
				victims[id].State = StateRunning
			}
			break
		}
	}
	victimsMu.Unlock()

	switch msgType {

	case dhcp.Discover:
		logger.Printf("Got Discover to %#v\n", h.ip.String())
		if vip != nil {
			return dhcp.ReplyPacket(
				p,
				dhcp.Offer,
				h.ip,
				*vip,
				h.leaseDuration,
				h.options.SelectOrderOrAll(options[dhcp.OptionParameterRequestList]),
			)
		}
		/* FIXME */
		if !h.allowNonVictims {
			logger.Println("Non-victim Discover ignored (enable with -nonvictims)")
			return nil
		}
		ip := h.findFree(nic)
		if ip == nil {
			logger.Println("Failed to find an IP")
			return nil
		}
		//logger.Println("Returning early from Discover")
		//return nil
		logger.Printf("Returning an IP: %s\n", ip)
		h.leases[ip.String()] = lease{
			NIC:    nic,
			Expiry: time.Now().Add(h.leaseDuration),
		}
		return dhcp.ReplyPacket(
			p,
			dhcp.Offer,
			h.ip,
			*ip,
			h.leaseDuration,
			h.options.SelectOrderOrAll(options[dhcp.OptionParameterRequestList]),
		)

	case dhcp.Request:
		if server, ok := options[dhcp.OptionServerIdentifier]; ok && !net.IP(server).Equal(h.ip) {
			logger.Println("Request for IP not for this server")
			return nil // Message not for this dhcp server
		}
		/*
			reqIP := net.IPv4zero
			copy(reqIP, net.IP(options[dhcp.OptionRequestedIPAddress]))
			if reqIP == nil {
				logger.Println("Using CIAddr")
				copy(reqIP, net.IP(p.CIAddr()))
			}
		*/
		reqIP := net.IP(options[dhcp.OptionRequestedIPAddress])
		if reqIP == nil {
			reqIP = net.IP(p.CIAddr())
		}
		// If This is one of our victims
		if vip != nil && reqIP.Equal(*vip) {
			logger.Println("This is a victim")
			return dhcp.ReplyPacket(p, dhcp.ACK, h.ip, reqIP, h.leaseDuration,
				h.options.SelectOrderOrAll(options[dhcp.OptionParameterRequestList]))
		}
		// Victims take their pre-assigned IP via the fast path above;
		// everyone else lands in the general lease-range flow below
		// (only reached when allowNonVictims is set).
		logger.Println("This is not a victim")

		if len(reqIP) != 4 {
			logger.Printf("IP isn't ipv4 %d %s\n", len(reqIP), reqIP)
			// maybe ? return dhcp.ReplyPacket(p, dhcp.NAK, h.ip, nil, 0, nil)
			return nil
		}
		if reqIP.Equal(net.IPv4zero) {
			logger.Println("IP is 0")
			// maybe ? return dhcp.ReplyPacket(p, dhcp.NAK, h.ip, nil, 0, nil)
			return nil
		}
		logger.Printf("Reasonable IP request for %s\n", reqIP)
		// The distributable range is h.start .. h.start+leaseRange inclusive.
		if !dhcp.IPInRange(h.start, dhcp.IPAdd(h.start, h.leaseRange), reqIP) {
			logger.Printf("IP %s outside lease range\n", reqIP)
			return nil
		}
		// Don't hand a non-victim an IP that belongs to a victim.
		if takenByVictim(reqIP, nic) {
			logger.Printf("IP %s belongs to a victim\n", reqIP)
			return nil
		}
		l, exists := h.leases[reqIP.String()]
		if !exists {
			nic := p.CHAddr().String()
			logger.Printf("New client %s = %s", nic, reqIP)
			h.leases[reqIP.String()] = lease{
				NIC:    nic,
				Expiry: time.Now().Add(h.leaseDuration),
			}
			logger.Println("leases")
			for nic, l := range h.leases {
				logger.Printf("%s: %#v\n", nic, l)
			}
		} else {
			// TODO if the mac doesn't match up
			if strings.ToLower(l.NIC) != strings.ToLower(p.CHAddr().String()) {
				// TODO reject the request
				logger.Printf("Rejecting request for %s from %s as it's current owned by %s\n", reqIP, p.CHAddr().String(), l.NIC)
				return dhcp.ReplyPacket(p, dhcp.NAK, h.ip, nil, 0, nil)
			}
			l.Expiry = time.Now().Add(h.leaseDuration)
		}
		return dhcp.ReplyPacket(p, dhcp.ACK, h.ip, reqIP, h.leaseDuration,
			h.options.SelectOrderOrAll(options[dhcp.OptionParameterRequestList]))

	case dhcp.Release, dhcp.Decline:
		// Leases are keyed by IP string; the client tells us which IP it is
		// releasing via the Requested Address (or Client IP for Release).
		reqIP := net.IP(options[dhcp.OptionRequestedIPAddress])
		if reqIP == nil {
			reqIP = net.IP(p.CIAddr())
		}
		logger.Printf("Release or Decline from %s of %s", p.CHAddr().String(), reqIP)
		if reqIP != nil {
			delete(h.leases, reqIP.String())
		}
	default:
		logger.Println("default")
	}
	logger.Println("Final return!")
	return nil
}

// takenByVictim reports whether ip is assigned to a victim (other than the
// one identified by excludeMac, which may be given in any case).
func takenByVictim(ip net.IP, excludeMac string) bool {
	victimsMu.RLock()
	defer victimsMu.RUnlock()
	for _, v := range victims {
		if v.IP == nil || !v.IP.Equal(ip) {
			continue
		}
		if excludeMac != "" && strings.EqualFold(v.Mac, excludeMac) {
			continue
		}
		return true
	}
	return false
}

func (h *DHCPHandler) findFree(mac string) *net.IP {
	logger := log.New(os.Stderr, "[dhcp] ", log.LstdFlags)
	// Clean out expired leases first so they don't block allocation.
	now := time.Now()
	for ip, l := range h.leases {
		if l.Expiry.Before(now) {
			delete(h.leases, ip)
		}
	}
	// If the ARP table already has an address for this MAC, offer it back —
	// but only if no victim owns that address.
	for n, m := range arp.Table() {
		if strings.ToLower(m) != strings.ToLower(mac) {
			continue
		}
		newip := net.ParseIP(n)
		if newip == nil {
			continue
		}
		if !takenByVictim(newip, mac) {
			return &newip
		}
	}
	// Otherwise allocate downward from the top of the lease range, skipping
	// IPs held by leases or victims.
	ip := dhcp.IPAdd(h.start, h.leaseRange)
	for ; ip[3] >= h.start[3]; ip[3]-- {
	top:
		for i := range h.leases {
			if i == ip.String() {
				ip[3]--
				goto top
			}
		}
		if takenByVictim(ip, mac) {
			ip[3]--
			goto top
		}
		logger.Printf("Offering %s\n", ip.String())
		out := make(net.IP, len(ip))
		copy(out, ip)
		return &out
	}
	logger.Println("Out of IPs!")
	return nil
}
