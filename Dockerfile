# Copyright (c) 2026 Jody Scott
# SPDX-License-Identifier: Apache-2.0
#
# Release image: the pre-built static doppelganger binary on a minimal base. The binary
# is built by the fleet's image pipeline against the fleet's merged protos, or by
# this repository's gates against its own (`just binaries`: bin/doppelganger-linux-<arch>,
# one per platform; release.yml's scripts/release-build.sh builds the same).

# The launcher every service runs under (github.com/tacplus-dev/launcher): PID 1
# that forwards signals, propagates the exit code, and kills a deadlocked child
# on gRPC health. It comes from a pinned launcher release, each binary's sha256
# from that release's checksums.txt: the build fails on any other binary. To move
# it, change the version and both checksums together.
ARG LAUNCHER_VERSION=v0.1.1
ARG LAUNCHER_SHA256_amd64=f1c6685461b798eb5fc438e87db1012afccef77256d40bd8879078881a6c1a88
ARG LAUNCHER_SHA256_arm64=34a6a263673fd53f7c55a0520068b0f218a6b8c35bcb6d18fa949808e01c3119
ARG BASE_IMAGE=alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

# Both launcher binaries are fetched and checked in one stage, and the final stage
# copies its platform's.
FROM scratch AS launcher
ARG LAUNCHER_VERSION
ARG LAUNCHER_SHA256_amd64
ARG LAUNCHER_SHA256_arm64
ADD --chmod=0755 --checksum=sha256:${LAUNCHER_SHA256_amd64} \
    https://github.com/tacplus-dev/launcher/releases/download/${LAUNCHER_VERSION}/launcher-linux-amd64 /launcher-amd64
ADD --chmod=0755 --checksum=sha256:${LAUNCHER_SHA256_arm64} \
    https://github.com/tacplus-dev/launcher/releases/download/${LAUNCHER_VERSION}/launcher-linux-arm64 /launcher-arm64

FROM ${BASE_IMAGE}
ARG VERSION=0.0.0
ARG VCS_REF=local
LABEL org.opencontainers.image.title="doppelganger" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${VCS_REF}" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.source="https://github.com/tacplus-dev/doppelganger"
# apk upgrade takes the line's security fixes the base tag has not been rebuilt with yet (#22), and the build
# fails below the fixed OpenSSL 3.5.10-r0 (libssl3, libcrypto3: CVE-2026-107494, CVE-2026-124709) and busybox
# 1.37.0-r32 (busybox, ssl_client: CVE-2026-140044), which 3.24.4's base lacks (tacplus-dev/tenantecho#28; no
# doppelganger issue). Alpine keeps no dated snapshot of its index, so what the upgrade installs moves with the
# index: the floors are what pin.
RUN apk upgrade --no-cache && apk add --no-cache ca-certificates && adduser -D -u 65532 app \
    && mkdir -p /var/lib/doppelganger && chown 65532:65532 /var/lib/doppelganger \
    && for floor in libssl3=3.5.10-r0 libcrypto3=3.5.10-r0 busybox=1.37.0-r32 ssl_client=1.37.0-r32; do \
         have="$(awk -v p="${floor%%=*}" '/^P:/ { n = substr($0, 3) } /^V:/ && n == p { print substr($0, 3) }' /lib/apk/db/installed)"; \
         [ -n "$have" ] && apk version -t "$have" "${floor#*=}" | grep -qx '[=>]' \
           || { echo "${floor%%=*} ${have:-(not installed)} is older than ${floor#*=} (tenantecho#28)" >&2; exit 1; }; \
       done
# /var/lib/doppelganger holds repo_dir and state_dir (see Config). Without a
# volume mounted there it is ephemeral; the deployment decides what backs it.
# The binary of this image's platform, as the gates built it: they run on one machine, so a
# single bin/doppelganger would ship that machine's binary into every platform's image.
ARG TARGETARCH
COPY bin/doppelganger-linux-${TARGETARCH} /usr/local/bin/doppelganger
USER 65532
COPY --from=launcher /launcher-${TARGETARCH} /usr/local/bin/launcher
ENV LAUNCH_CMD="doppelganger" HEALTH_PORT=8444
ENTRYPOINT ["launcher"]
