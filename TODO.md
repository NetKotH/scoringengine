# TODO

Logic errors found during code review, not yet fixed. (The original review's #1 and #7 are done on `fix-lease-race`; items here are renumbered 1–5.)

## Real bugs

### 1. `dhcphandler.go` — dead code after unconditional `return nil`

The `return nil // TODO no dhcp for non victims` in the `dhcp.Request` case makes everything below it unreachable: the IPv4 sanity checks, the `leaseNum` range check, the lease-exists/NAK-on-MAC-mismatch logic, and the non-victim ACK path. All dead. Also `leaseNum > h.leaseRange` should be `>=` — with `leaseRange = 49` and indices 0–48, index 49 passes the check but is out of range. `go vet` flags the unreachable code.

### 2. `containers.go` — container state never goes back down

State is set to `StateRunning` when `c.State == "running"` but there's no `else` — a stopped container stays "running" on the scoreboard forever. Same for `LastSeen`: it's never updated for containers, so after 3× `scoreinterval` they fall into the crash path in `checkVictims`.

### 3. `checks.go` — VM crash logic applied to zero-value VMs for containers

`checkVictims` calls `victims[i].VM.Poweroff()` / `.Start()` unconditionally, but container victims have a zero-value `vboxmanage.VM` (no name set), so those calls run VBoxManage against an empty VM. There's no `Type == "VM"` check.

### 4. `vm.go` — static IP clobbers the allocation cursor

`freeIP = net.ParseIP(staticIP)` overwrites the persistent `freeIP` cursor with the static IP. The next VM without a static IP then allocates starting *after* that static IP, which can collide with other statically-assigned victims. Also, if `net.ParseIP` returns nil (bad metadata), the next `freeIP[3]++` panics.

### 5. `checks.go` + `routes.go` — score compounds every cycle

Every `checkVictims` pass (default: every minute) appends a *new* `EventPlantFlag` for as long as a team's flag is up, and `handleRoot` scores `+= int(e.Type)` (i.e. +1 per event). So a team holding a target earns 1 point/minute indefinitely, and events are never deduplicated. If one point per capture is intended, check whether an event for (team, victim) already exists before appending.

## Smaller issues

1. `vm.go` — `mac := vmRaw.MAC[nicID-1]` panics if `netkoth.nic` is larger than the VM's NIC count (no bounds check).
2. `vm.go` — `freeIP[3]++` has no wraparound; after 255 it overflows to 0 and can re-offer the bridge IP itself.
3. `byip.go` — sorts IPs as strings, so `10.0.0.10` sorts before `10.0.0.2`. Use `bytes.Compare` on the 4-byte form for numeric order.
4. `checks.go` — `http.Get` uses the default transport with no timeout; one hung victim blocks the entire check loop (and therefore all scoring and event saving).
5. `dnshandler.go` — `r.Question[0]` panics on a query with no questions; also only `TypeA` gets an answer — AAAA queries get an empty, non-authoritative reply.
6. `routes.go` — `templateFile` is never closed (leaks a fd per request) and the `ioutil.ReadAll` error is dropped before `Parse`.
7. `main.go` — `time.ParseDuration` error unchecked; a bad `scoreinterval` in config yields `0` and a busy-loop in the check loop.
8. `vm.go` — `if vm.VM.Snapshots == nil` checks the snapshot list captured *before* `MakeSnapshot`, and the `dirty` branch deletes/recreates "Fresh" every cycle whenever `Nic`/`Bridge` metadata doesn't stick — worth verifying `Modify` actually persists, or this loops on restore+modify forever.