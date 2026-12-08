set shell := ["bash", "-eu", "-o", "pipefail", "-c"]

default: build

# Regenerate the tacplus Go model (./tacplus, git-ignored) from ./proto.
tacplus:
    tacplus build --tag latest

build:
    go build -o doppelganger ./cmd/doppelganger

test:
    go test ./internal/...

# The release image's binary, for each of its platforms (the Dockerfile COPYs bin/doppelganger-linux-${TARGETARCH}):
# the release pipeline ships what the gates built, and they run on one machine, so they build it for every
# platform, not their runner's alone. The flags are scripts/release-build.sh's.
binaries: tacplus
    for arch in amd64 arm64; do CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -ldflags="-s -w" -o "bin/doppelganger-linux-$arch" ./cmd/doppelganger; done

# What the looper (and a person before pushing) runs: generate, then format, vet, build, test, then the
# release image's binaries.
gates: tacplus && binaries
    test -z "$(gofmt -l cmd internal)"
    go vet ./cmd/... ./internal/...
    go build ./cmd/... ./internal/...
    go test ./internal/...
    scripts/release_test.sh

install:
    go install ./cmd/doppelganger

run-daemon: build
    ./doppelganger daemon

# Run the daemon under launchd (starts at login, restarts if it dies).
install-agent: install
    cp dist/com.seabeam.doppelganger.plist ~/Library/LaunchAgents/
    launchctl bootout gui/$(id -u)/com.seabeam.doppelganger 2>/dev/null || true
    launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/com.seabeam.doppelganger.plist

uninstall-agent:
    launchctl bootout gui/$(id -u)/com.seabeam.doppelganger 2>/dev/null || true
    rm -f ~/Library/LaunchAgents/com.seabeam.doppelganger.plist
