//go:build !generate
// +build !generate

package main

import (
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"sync"
	"syscall"
	"time"

	vboxmanage "github.com/brimstone/go-vboxmanage"
	dhcp "github.com/krolaw/dhcp4"
	"github.com/krolaw/dhcp4/conn"
	apachelog "github.com/lestrrat-go/apache-logformat"
	"github.com/miekg/dns"
	"github.com/spf13/viper"
)

type StateType string

const (
	StateOffline = "offline"
	StateRunning = "online"
	StateCrashed = "crashed"
)

type victim struct {
	Controller  string
	IP          net.IP
	LastSeen    time.Time
	LastSeenRel time.Duration
	Mac         string
	Name        string
	Type        string
	VM          vboxmanage.VM
	State       StateType
	visited     bool
}

var victims map[string]*victim

// victimsMu guards the victims map and Events slice. The DHCP goroutine,
// the HTTP handlers, and the main check loop all touch this state.
var victimsMu sync.RWMutex

type templateVars struct {
	Teams   []TeamScore
	Victims []victim
}
type TeamScore struct {
	Name  string
	Score int
}

type EventType int

const (
	//EventBeacon    = 1
	//EventFoundFlag = 2
	EventPlantFlag = 1
)

type Event struct {
	Team   string
	Type   EventType
	Victim string
	When   time.Time
}

var Events []*Event

// unused for now
// var Assets http.FileSystem

var teamRe *regexp.Regexp

var bridgeIP net.IP
var scoreinterval time.Duration

func saveEvents() {
	logger := log.New(os.Stderr, "[saveEvents] ", log.LstdFlags)
	eventFile := "events.json"

	victimsMu.Lock()
	data, err := json.MarshalIndent(Events, "", "  ")
	victimsMu.Unlock()
	if err != nil {
		log.Printf("Failed to marshal events: %v", err)
		return
	}

	err = os.WriteFile(eventFile, data, 0644)
	if err != nil {
		log.Printf("Failed to write events to file: %v", err)
		return
	}

	victimsMu.RLock()
	n := len(Events)
	victimsMu.RUnlock()
	logger.Printf("Saved %d events to %s", n, eventFile)
}

func loadEvents() {
	logger := log.New(os.Stderr, "[loadEvents] ", log.LstdFlags)
	eventFile := "events.json"

	_, err := os.Stat(eventFile)
	if os.IsNotExist(err) {
		// File doesn't exist, start with empty Events
		logger.Println("events.json does not exist, starting with empty Events")
		return
	}
	if err != nil {
		logger.Printf("Failed to stat events.json: %v", err)
		return
	}

	data, err := os.ReadFile(eventFile)
	if err != nil {
		logger.Printf("Failed to read events.json: %v", err)
		return
	}

	var loadedEvents []*Event
	err = json.Unmarshal(data, &loadedEvents)
	if err != nil {
		logger.Printf("Failed to unmarshal events from events.json: %v", err)
		return
	}

	victimsMu.Lock()
	Events = loadedEvents
	victimsMu.Unlock()

	logger.Printf("Loaded %d events from %s", len(loadedEvents), eventFile)
}

func main() {
	logger := log.New(os.Stderr, "[main] ", log.LstdFlags)

	nonVictims := flag.Bool("nonvictims", false, "also issue DHCP leases to non-victim clients")
	flag.Parse()

	// Handle signals
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		s := <-sig
		logger.Printf("Got signal: %#v\n", s)
		os.Exit(0)
	}()

	//vboxmanage.Loglevel = 0

	viper.SetConfigName("config")
	viper.AddConfigPath(".")
	viper.SetDefault("bridge", "eth0")
	viper.SetDefault("scoreinterval", "1m")
	err := viper.ReadInConfig()
	if err != nil {
		logger.Println("Unable to load config file, using defaults")
	}

	teamRe = regexp.MustCompile("<team>([A-Za-z0-9]+)</team>")

	victims = make(map[string]*victim)

	l, _ := apachelog.New(`%h %l %u %t "%r" %>s %b "%{Referer}i" "%{User-agent}i" "%v"`)

	// Setup a custom mux for timing
	muxs := newHotspotMux(handleRoot)
	// Setup an actual https server
	srvs := &http.Server{
		Addr:           ":443",
		Handler:        l.Wrap(muxs, os.Stderr),
		ReadTimeout:    10 * time.Second,
		WriteTimeout:   10 * time.Second,
		MaxHeaderBytes: 1 << 20,
		TLSConfig:      setupTLS(),
		TLSNextProto:   make(map[string]func(*http.Server, *tls.Conn, http.Handler), 0),
	}

	// Figure out the ip of the bridge interface
	iface, err := net.InterfaceByName(viper.GetString("bridge"))
	if err != nil {
		logger.Print("Perhaps the bridge address doesn't exist?")
		panic(err)
	}
	addrs, err := iface.Addrs()
	if err != nil {
		logger.Print("Perhaps the bridge address doesn't exist?")
		panic(err)
	}
	for _, addr := range addrs {
		switch v := addr.(type) {
		case *net.IPNet:
			if len(v.Mask) == 16 {
				continue
			}
			bridgeIP = v.IP
		case *net.IPAddr:
			bridgeIP = v.IP
		}
		if bridgeIP.To4() == nil {
			continue
		}
	}

	bridgeIP = bridgeIP.To4()
	// If the bridge IP is unset
	if bridgeIP.Equal(net.IPv4zero) || bridgeIP == nil {
		logger.Fatalf("No IP found on bridge interface %s\n", iface.Name)
	}
	logger.Printf("bridgeIP: %s\n", bridgeIP)

	leases := make(map[string]lease)
	mux := newHotspotMux(handleRootRedirect)
	mux.HandleFunc("/debug", func(w http.ResponseWriter, r *http.Request) {
		victimsMu.Lock()
		victimsCopy := make(map[string]*victim, len(victims))
		for k, v := range victims {
			victimsCopy[k] = v
		}
		victimsMu.Unlock()
		jsonString, err := json.MarshalIndent(map[string]interface{}{
			"leases":  leases,
			"victims": victimsCopy,
		}, "", "    ")
		if err != nil {
			fmt.Println("Error:", err)
			return
		}

		fmt.Fprintf(w, "%s", jsonString)
	})
	srv := &http.Server{
		Addr:           ":80",
		Handler:        l.Wrap(mux, os.Stderr),
		ReadTimeout:    10 * time.Second,
		WriteTimeout:   10 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}

	scoreinterval, err = time.ParseDuration(viper.GetString("scoreinterval"))
	dhcphandler := &DHCPHandler{
		ip:              bridgeIP,
		leaseDuration:   scoreinterval,
		start:           bridgeIP,
		leaseRange:      49, // TODO figure out how to make this a touch more dynamic.
		leases:          leases,
		allowNonVictims: *nonVictims,
		options: dhcp.Options{
			dhcp.OptionSubnetMask:       []byte{255, 255, 255, 0},
			dhcp.OptionDomainNameServer: []byte(bridgeIP), // Presuming Server is also your DNS server
		},
	}

	//var done chan bool
	// Setup dhcp server
	go func() {
		logger.Printf("Starting DHCP server on %s\n", viper.GetString("bridge"))
		connection, err := conn.NewUDP4BoundListener(viper.GetString("bridge"), ":67")
		if err != nil {
			// echo out setcap command
			logger.Printf("Error starting DHCP Server: %s\n", err)
			logger.Println("Does this have the right capabilities?")
			// TODO make sure this wins the race against the other servers
			logger.Fatalf("setcap cap_net_bind_service,cap_net_raw+ep %s\n", os.Args[0])
		}
		//done <- true
		if err := dhcp.Serve(connection, dhcphandler); err != nil {
			logger.Fatalf("Error with DHCP Server: %s\n", err)
		}
	}()

	//<-done
	// Setup http server
	go func() {
		logger.Println("Starting http service")
		// Start the server
		if err := srv.ListenAndServe(); err != nil {
			logger.Fatalf("Error starting server: %s\n", err)
		}
		os.Exit(1)
	}()

	// Setup https server
	go func() {
		logger.Println("Starting https service")
		// Start the server
		if err := srvs.ListenAndServeTLS("", ""); err != nil {
			logger.Fatalf("Error starting server: %s\n", err)
		}
		os.Exit(1)
	}()

	// Setup dns server
	go func() {
		logger.Println("Starting dns service")
		srv := &dns.Server{Addr: bridgeIP.To4().String() + ":53", Net: "udp"}
		srv.Handler = &dnshandler{}
		if err := srv.ListenAndServe(); err != nil {
			logger.Fatalf("Failed to set udp listener %s\n", err.Error())
		}
	}()

	// Give services a chance to start
	logger.Println("Waiting for services to start before starting VMs")
	time.Sleep(time.Second * 2)
	logger.Println("Starting victim checks")
	// Start target system checks in the foreground
	loadEvents()
	for {
		logger.Println("top of check loop")
		refreshVMs()
		refreshContainers()
		checkVictims()
		// TODO make this a ticker instead
		// save events to events.json
		saveEvents()
		time.Sleep(scoreinterval)
	}
}
