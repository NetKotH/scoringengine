scoringengine
=============

This is the new scoring engine for NetKotH.

This is still a WIP. Its first trial run will be at atl2600 on 2018/7/6

DNS serves an A record for every query, all pointing at the bridge IP.

## Usage

```sh
scoringengine [-nonvictims]
```

By default only victims (VMs in the NetKotH VBox group and Docker containers
labeled `victim`) are offered an IP on DHCP Discover; other clients are
ignored. `-nonvictims` also hands out leases from the free range to
non-victim clients.
