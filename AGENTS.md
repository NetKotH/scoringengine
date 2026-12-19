# scoringengine

Scoring engine for NetKotH. It tracks VirtualBox VMs and Docker containers
("victims") on a bridge network, hands them DHCP leases, answers DNS for the
bridge, fetches each victim's homepage to find planted `<team>` flags, keeps
a scoreboard, and persists scoring events to `events.json`.

## Requirements

- Go (see `go.mod`; uses generics-free, modern stdlib — go 1.25)
- On a real deployment: VirtualBox (`vboxmanage` on PATH), Docker, a Linux
  bridge interface, and `setcap cap_net_bind_service,cap_net_raw+ep` on the
  built binary so it can bind :53/:67/:80/:443.

## Build

```sh
make            # go generate + go build -v -o scoringengine + setcap
go build -v .   # plain build without setcap/mv steps
```

`certs_gen.go` regenerates `certs.go` (embedded Let's Encrypt cert/key) via
`go generate`. Run `make package` for that step alone.

## Test

```sh
go test -v .            # unit tests (sorting, events persistence, HTTP
                        # handlers, DNS/DHCP handlers, TLS setup)
make test               # full end-to-end: builds and runs ./scoringengine
```

Tests chdir into `t.TempDir()` per test and reset the global state
(`victims`, `Events`, `teamRe`, `bridgeIP`), so they are not parallel-safe
— don't add `t.Parallel()` without reworking the globals.

## Structure

- `main.go` — wiring: config (viper), servers, check loop, event persistence
- `routes.go` — HTTPS `/` handler: template selection, scoring table render
- `hotspot.go` — captive-portal/connectivity routes (NCSI, Chrome/Android,
  Apple CNA) registered on both the HTTP and HTTPS muxes
- `default.go` — builtin HTML template (`indexTemplate`)
- `checks.go` — victim health checks and flag retrieval (`checkTeam`)
- `vm.go` / `containers.go` — refresh victim lists from VBox / Docker
- `dhcphandler.go` / `dnshandler.go` — DHCP lease and DNS serving
- `https.go` / `certs*.go` — TLS server setup and generated cert bundle
- `byscore.go` / `byip.go` — sort orders
- `www/` — user-editable templates; missing ones are written from
  `indexTemplate` on first request
- `test/` — deployment scaffolding (Dockerfile, Vagrant)

## Gotchas

- Globals galore: `victims`, `Events`, `bridgeIP`, `teamRe`,
  `scoreinterval` are package-level and initialized in `main()`.
- `handleRoot` maps `/` to `www/index.html.tmpl` and falls back to the raw
  file server for anything without a template.
- DNS sends every A query to the bridge, so devices probe for a captive
  portal; `newHotspotMux` answers those probes (`/nis.txt`,
  `/generate_204`, `/hotspot-hotspot-list`, etc.) so they show online.
  Probes take precedence over the scoreboard fallthrough.
- Scoring counts `int(EventType)` per event, so event types double as point
  values; `EventPlantFlag` = 1.