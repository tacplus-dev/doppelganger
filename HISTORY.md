# History: doppelganger

Append-only: add entries at the end, never edit or remove one (CI enforces it). One line each:
`- <YYYY-MM-DD> <who: looper|agent|jody> <kind: issue|decision|release|deploy> <one line> (<links>)`

- 2026-10-29 looper issue Bump golang.org/x/net to v0.62.0+ (GO-2026-6866, GO-2026-6860) (#8, 1931c4b)
- 2026-10-29 looper issue go.mod: go 1.26.9 → 1.26.10 (crypto/x509 GO-2026-6809, reachable) (#9, 283607c)
- 2026-11-02 looper issue Context repo moved to github.com/jodydadescott/jody: PRs instead of MRs; main is not server-protected (#11, 15d9801)
- 2026-11-03 looper issue Trace propagation: no handler forwards its inbound trace_id to llmproxy, the record query plane or its publishes, and none is tested (#12, c1f62db)
- 2026-11-06 looper issue Declare the tacplus floor: 2.4 (#1)
- 2026-11-06 looper issue Base image: alpine:3.22 → alpine:3.24 (latest Alpine line) (#5)
- 2026-11-06 looper issue Write records to Stratum through its write surface: Stratum no longer ingests them from the event bus (#7, 89f440c)
- 2026-11-06 looper issue Gates: justfile has no `gates` recipe, so `just gates` fails on main (#4)
- 2026-11-06 looper issue Bump golang.org/x/net to v0.60.0+ (5 HTTP/2 CVEs, GO-2026-6603/6610/6611/6612/6617) (#3)
- 2026-11-07 looper issue tacplus floor 2.5 is behind the latest released line (2.6): move the floor to 2.6 and commit tacplus.lock (#13)
- 2026-11-14 looper issue go.mod: go 1.26.10 → 1.26.11 (net/http GO-2026-6859, reachable) (#14, c8e1964)
- 2026-11-14 looper release v0.1.1 (https://github.com/tacplus-dev/doppelganger/releases/tag/v0.1.1)
- 2026-11-15 looper release v0.2.0 (https://github.com/tacplus-dev/doppelganger/releases/tag/v0.2.0)
- 2026-11-15 looper issue Release: tag vMAJOR.MINOR.PATCH (start at v0.1.0) and publish its image (#2, 759af5e)
- 2026-11-15 looper issue Declare route fields: a target tenant on every tenant-owned rpc, floor 2.5 (#6)
- 2026-11-17 looper issue Releases are built with the pinned build image's go1.27.3: GO-2026-6859 still ships in the 0.2.0 and 0.1.1 images (re-pin tacplus.lock to 2.6.13, go1.27.4) (#21)
- 2026-11-17 looper issue Dockerfile has no HEALTHCHECK (trivy DS-0026, new in the build's security checks) (#23)
- 2026-11-23 looper release v0.2.2 (https://github.com/tacplus-dev/doppelganger/releases/tag/v0.2.2)
- 2026-11-23 looper issue Pinned images behind their lines: relock (tacplus.lock: tacplus 2.6.13 → 2.6.14, and 1 more) (#24)
- 2026-11-25 looper release v0.2.3 (https://github.com/tacplus-dev/doppelganger/releases/tag/v0.2.3)
- 2026-11-25 looper issue Pinned images behind their lines: relock (Dockerfile: alpine:3.24 → alpine:3.24) (#26)
- 2026-11-28 looper issue Pinned images behind their lines: relock (tacplus.lock: tacplus 2.6.14 → 2.6.16, and 1 more) (#27)
- 2026-11-29 looper issue Pinned images behind their lines: relock (tacplus.lock: tacplus 2.6.16 → 2.6.17, and 1 more) (#28)
- 2026-12-01 looper release v0.2.4 (https://github.com/tacplus-dev/doppelganger/releases/tag/v0.2.4)
- 2026-12-01 looper release v0.2.5 (https://github.com/tacplus-dev/doppelganger/releases/tag/v0.2.5)
- 2026-12-07 agent issue The release image's apk upgrade fails the build below libssl3, libcrypto3 3.5.10-r0 and busybox 1.37.0-r32 (alpine 3.24.4's CVE-2026-107494, CVE-2026-124709, CVE-2026-140044) (tacplus-dev/tenantecho#28; no issue in this repository)
- 2026-12-08 looper release pipeline would refuse the image at publish (main 232f274: bin/doppelganger, launcher-linux-*): gates build bin/doppelganger-linux-{amd64,arm64}, the Dockerfile COPYs its platform's and fetches the launcher v0.1.0 by checksum
- 2026-12-08 looper issue tacplus pinned to main at 5e7e5901 (its main release) instead of the tag 2.8.1, with the main-built build image 20261207-5728ae2: the release cycle pins a tacplus main build (rule 5), and the fleet refuses a release built with another tacplus than main's (fleet-seatrials ci/releases.sh, D4) (tacplus-dev/tacplus#1169)
- 2026-12-08 project looper Dockerfile: the launcher probes HEALTH_PORT=8444, the chassis's plaintext health_probe_port, not the TLS port 8443: pointed at 8443 without HEALTH_CA the launcher (v0.1.0) fails every probe and kills the child after 5 minutes, which restarted every pod of this image every 5-7 minutes in fleet-seatrials (tacplus-dev/tacplus#1169, the deploys of 2026-12-08); the release test pins the line
- 2026-12-08 project looper tacplus.lock: tacplus main commit 5e7e5901 → 591a2681 (the chassis: Go pool drops its active endpoint when none is routable, Rust static pool keeps redialing endpoints down at startup, Rust/Java keep the refresh token across renewals: tacplus#1246, #1248, #1249); build image unchanged
- 2026-12-10 project looper: pin tacplus main 4437592c (tacplus#1256: the explicit tenant settings-write grant; stratum's contract now declares its SliceWriter, which an older tacplus cannot read); build image unchanged.
- 2026-12-10 project looper: golang.org/x/net v0.62.0 → v0.64.0 (GO-2026-7051, GO-2026-7052, tacplus#1169); tidy moved golang.org/x/text v0.44.0, golang.org/x/sync v0.25.0, golang.org/x/sys v0.50.0 with it; the go1.27.5 standard library (GO-2026-7037/7038/7039/7049/7051/7052) comes with the tacplus build image published after its go1.27.5 floor, pinned in a following commit
- 2026-12-10 project looper: go.mod selects toolchain go1.27.5 (GO-2026-7037/7038/7039/7049/7051/7052, tacplus#1169): the build image (build:20261207-5728ae2, go1.27.4) runs with GOTOOLCHAIN=auto, so its go switches to go1.27.5 for this module, and the binary and `govulncheck ./...` show go1.27.5; a GOTOOLCHAIN=local build ignores the line rather than failing. Redundant, and harmless, once the build image pin carries go1.27.5
- 2026-12-11 project looper: tacplus pin → main d235a070 (#1261 no network write on fleet config roots, #1260 flock purge) and build image 20261211-b087e16 (go1.27.5, x/net 0.64.0; tacplus#1169)
- 2026-12-11 project looper: launcher v0.1.0 → v0.1.1 (launcher 50b47a5: go1.27.5, x/net 0.64.0; v0.1.0 carried go1.27.4's GO-2026-7037/7038/7039/7049/7051/7052; tacplus#1169)
- 2026-12-11 project looper: tacplus pin → main 6c553eec, tacplus's release commit (same compiler as d235a070; D4 matches records by exact commit; tacplus#1169)
- 2026-12-11 project looper: tacplus pin → main 7fcf10b4, the rustls 0.23.49 builder fix (D4 matches records by exact commit; tacplus#1169)
- 2026-12-12 project looper: tacplus pin → main b02000fe, the post-acceptance batch (kernel#35 tid, #1259, #132 trace publisher import, #1038; tacplus#1169)
- 2026-12-13 project looper: tacplus pin → main 987bf3cd (#1038: the fleet build table from registry declarations; the fleet release check wants records built with tacplus's release record)
- 2026-12-14 project looper: tacplus pin → main 8a65bbc1 (#1169: the Go pool keeps its active endpoint through a health blip; the fleet release check wants records built with tacplus's release record)
