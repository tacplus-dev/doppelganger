#!/usr/bin/env bash
# Tests of the release scripts (.github/workflows/release.yml): scripts/release-tags.sh and
# scripts/release-notes.sh, on a throwaway repository with its own tags, and of the Dockerfile the release
# image is built from. Run by `just gates`.
#
#   scripts/release_test.sh
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
repo="$(mktemp -d)"
trap 'rm -rf "$repo"' EXIT
fails=0

check() { # name got want
  if [[ "$2" == "$3" ]]; then
    echo "ok   $1"
  else
    echo "FAIL $1: got [$2], want [$3]"
    fails=$((fails + 1))
  fi
}
refused() { # name command...
  local name="$1"; shift
  if "$@" >/dev/null 2>&1; then
    echo "FAIL $name: not refused"
    fails=$((fails + 1))
  else
    echo "ok   $name"
  fi
}

cd "$repo"
git init -q -b main
git config user.email test@example.invalid
git config user.name test
commit() { git commit -q --allow-empty -m "$1"; }
tags() { "$here/release-tags.sh" "$@"; }
notes() { "$here/release-notes.sh" "$@"; }

commit "first"
commit "second"
git tag -a v0.1.0 -m v0.1.0
check "first release: version and line" "$(tags v0.1.0)" "0.1.0 0.1"
check "first release: every commit" "$(notes v0.1.0 | sed 's/ ([0-9a-f]*)$//')" "$(printf 'Changes:\n\n- second\n- first')"

commit "a fix"
git tag v0.1.1
check "a patch moves its line" "$(tags v0.1.1)" "0.1.1 0.1"
check "the older patch no longer moves the line" "$(tags v0.1.0)" "0.1.0"
check "a patch's notes" "$(notes v0.1.1 | sed 's/ ([0-9a-f]*)$//')" "$(printf 'Changes since v0.1.0:\n\n- a fix')"

commit "a feature"
git tag v0.2.0
git checkout -q -b release/0.1 v0.1.1
commit "a fix on 0.1"
git tag v0.1.2
check "a patch on an older line moves that line" "$(tags v0.1.2)" "0.1.2 0.1"
check "and not the newer line" "$(tags v0.2.0)" "0.2.0 0.2"
check "an older line's notes: since its own previous patch" "$(notes v0.1.2 | sed 's/ ([0-9a-f]*)$//')" "$(printf 'Changes since v0.1.1:\n\n- a fix on 0.1')"

git checkout -q main
for i in $(seq 2 10); do commit "fix $i"; git tag "v0.2.$i"; done
check "by version, not lexically: 0.2.10 is the line's highest" "$(tags v0.2.10)" "0.2.10 0.2"
check "0.2.9 is not" "$(tags v0.2.9)" "0.2.9"
check "the highest release, by version" "$("$here/release-tags.sh" --highest)" "v0.2.10"

git tag v0.3.0-rc.1
check "a pre-release: only its own tag" "$(tags v0.3.0-rc.1)" "0.3.0-rc.1"
check "a pre-release is not the highest release" "$("$here/release-tags.sh" --highest)" "v0.2.10"
check "a pre-release's notes: since the release below it" "$(notes v0.3.0-rc.1 | head -1)" "Changes since v0.2.10:"

refused "not a version: refused (tags)" tags 0.1.0
refused "not a version: refused (tags, v1.2)" tags v1.2
refused "not a version: refused (notes)" notes main

# The image takes its base's security fixes without waiting for the next point image (#22): the first apk
# command upgrades the packages the base already has, in the layer that adds the image's own.
check "the Dockerfile upgrades the base's packages before adding its own" \
  "$(grep -o 'apk [a-z]* --no-cache' "$here/../Dockerfile" | head -2 | tr '\n' ' ')" \
  "apk upgrade --no-cache apk add --no-cache "

# The image takes the Alpine fixes its base tag lags (tacplus-dev/tenantecho#28): its stage runs apk upgrade, then fails the build
# below the fixed OpenSSL (CVE-2026-107494, CVE-2026-124709) and busybox (busybox, ssl_client: CVE-2026-140044).
# The RUN script that does it is the last stage's, its lines joined as docker joins them, and it parses (bash -n:
# bash reads every construct the script's sh uses).
dockerfile="$here/../Dockerfile"
stage="$(awk 'toupper($1) == "FROM" { s = "" } { s = s $0 "\n" } END { printf "%s", s }' "$dockerfile")"
upgrade="$(awk '/^RUN apk upgrade --no-cache / { on = 1 } on { l = $0; more = sub(/\\$/, "", l); printf "%s", l; if (!more) exit }' <<<"$stage" | sed '1s/^RUN //')"
for want in 'apk add --no-cache' 'libssl3=3.5.10-r0' 'libcrypto3=3.5.10-r0' 'busybox=1.37.0-r32' 'ssl_client=1.37.0-r32' 'apk version -t' 'exit 1'; do
  check "the last stage's apk upgrade holds '$want'" "$(grep -qF -e "$want" <<<"$upgrade" && echo yes || echo no)" "yes"
done
check "the apk upgrade's RUN script parses" "$(bash -n <<<"$upgrade" 2>&1 && echo ok)" "ok"

# The release pipeline (tacplus-dev/looper's publish) builds the image for linux/amd64 and linux/arm64 in one
# build, from what the gates built on one machine: the Dockerfile COPYs the binary of its platform, by a
# ${TARGETARCH} path, and nothing from beside it without one, or one machine's binary would ship in every
# platform's image. The launcher comes from the launcher stage, each binary by its checksum.
instructions="$(awk '/^[[:space:]]*#/ { next } { l = l $0 } /\\[[:space:]]*$/ { sub(/\\[[:space:]]*$/, " ", l); next } { print l; l = "" }' "$dockerfile")"
check "the last stage COPYs its platform's doppelganger" \
  "$(grep -cxF 'COPY bin/doppelganger-linux-${TARGETARCH} /usr/local/bin/doppelganger' <<<"$stage")" "1"
check "the last stage declares ARG TARGETARCH before that COPY" \
  "$(awk '/^ARG TARGETARCH$/ { a = 1 } /^COPY bin\/doppelganger-linux-/ { print (a ? "yes" : "no"); exit }' <<<"$stage")" "yes"
check "the last stage COPYs its platform's launcher from the launcher stage" \
  "$(grep -cxF 'COPY --from=launcher /launcher-${TARGETARCH} /usr/local/bin/launcher' <<<"$stage")" "1"
check "the launcher probes the chassis's plaintext health port 8444, not the TLS port (launcher README: a probe at 8443 without HEALTH_CA fails and kills the child after 5 min)" \
  "$(grep -cxF 'ENV LAUNCH_CMD="doppelganger" HEALTH_PORT=8444' <<<"$stage")" "1"
beside="$(while read -r ins args; do
  [[ "${ins^^}" == COPY || "${ins^^}" == ADD ]] && [[ " $args" != *" --from="* ]] || continue
  read -ra w <<<"$(sed -E 's/(^|[[:space:]])--[a-z-]+(=[^[:space:]]*)?/ /g' <<<"$args")"
  for a in "${w[@]:0:${#w[@]}-1}"; do [[ "$a" == *://* || "$a" == *'${TARGETARCH}'* ]] || printf '%s ' "$a"; done
done <<<"$instructions")"
check "nothing is copied from beside the Dockerfile without \${TARGETARCH}" "$beside" ""
check "every ADD by URL is checked by its sha256" \
  "$(grep -E '^ADD .*://' <<<"$instructions" | grep -cv -e '--checksum=sha256:')" "0"
# The gates build that binary for both platforms (`binaries`, with a go that only says what it was asked).
mkdir -p "$repo/.go" "$repo/.binaries"
printf '#!/usr/bin/env bash\necho "CGO_ENABLED=$CGO_ENABLED GOOS=$GOOS GOARCH=$GOARCH go $*" >>"$GO_LOG"\n' >"$repo/.go/go"
chmod +x "$repo/.go/go"
GO_LOG="$repo/.go.log" PATH="$repo/.go:$PATH" \
  just --justfile "$here/../justfile" --working-directory "$repo/.binaries" --no-deps binaries >/dev/null 2>&1 || true
check "just binaries builds doppelganger for amd64 and arm64" "$(cat "$repo/.go.log" 2>/dev/null)" \
  "$(for arch in amd64 arm64; do echo "CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags=-s -w -o bin/doppelganger-linux-$arch ./cmd/doppelganger"; done)"
check "the gates run just binaries" "$(just --justfile "$here/../justfile" --show gates | grep -E "^gates:" | grep -cw binaries)" "1"

if ((fails)); then
  echo "release_test.sh: $fails failed"
  exit 1
fi
echo "release_test.sh: all passed"
