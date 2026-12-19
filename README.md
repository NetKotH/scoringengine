scoringengine
=============

This is the new scoring engine for NetKotH.

This is still a WIP. Its first trial run will be at atl2600 on 2018/7/6

## URLs

The engine serves the scoreboard over HTTPS and answers the standard
captive-portal / connectivity probes on both the HTTP (:80) and HTTPS
(:443) servers, so devices whose DNS points at the bridge report online
instead of flipping into captive-portal mode. Anything not matched below
falls through to the scoreboard (HTTPS) or a redirect to
`https://scoreboard.netkoth.org` (HTTP).

| URL | Served by | Response |
| --- | --- | --- |
| `/` | scoreboard | scoreboard page (or redirect on HTTP) |
| `/debug` | HTTP server | JSON dump of leases and victims |
| `/nis.txt` | NCSI (Windows) | body `Microsoft NCSI` |
| `/probe.txt` | NCSI (Windows) | body `Microsoft NCSI` |
| `/hotspot/` (e.g. `/hotspot/detecthtml.txt`) | NCSI (Windows) | small "Kindly registered / Online" HTML page |
| `/warm_html.html` | NCSI (Windows) | same online HTML page |
| `/hotspot-hotspot-list` | Apple CNA | empty `204` |
| `/library/` | Apple CNA | empty `204` |
| `/generate_204` | Chrome / Android | empty `204` (means "no captive portal") |
| `/gen_204` | Chrome telemetry | `200`, body `OK` |
| `/http/pcaptive_portal.txt` | Firefox | body `1` |
| `/favicon.ico` | browsers | inline SVG icon |

DNS serves an A record for every query, all pointing at the bridge IP.
