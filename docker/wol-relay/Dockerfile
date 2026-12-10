# wol-relay — the token-authenticated queue an ESP32 behind CGNAT polls, so a
# phone anywhere can trigger a Wake-on-LAN packet on the home LAN.
#
# One stdlib-only Go binary, no database, no outbound network. The relay only
# holds a single pending flag in memory.
#
# ca-certificates and curl are here for the same reason as every other image in
# this repo: the compose healthcheck shells out to curl, and keeping one runtime
# recipe means one thing to review. Neither is used by the relay itself.
#
# Context is the repo root (see compose `dockerfile:`).
#
# Base images are pinned by digest, as global ARGs, so a rebuild of this file
# reproduces the same toolchain months later — the floating `golang:1.27-alpine`
# and `alpine:3.24.3` tags move under us, and a silent toolchain change is what
# turns into an unexplainable build diff. Global (before the first FROM) rather
# than stage-scoped: podman resolves a stage-scoped ARG in a later FROM to
# nothing and fails with a misleading `no FROM statement found`. The digests are
# the same ones health-api and retention pin — one builder, one runtime.
#
#   podman build --build-arg GO_IMAGE=golang@sha256:<new> \
#                --build-arg RUNTIME_IMAGE=alpine@sha256:<new> \
#                -f docker/wol-relay/Dockerfile .
ARG GO_IMAGE=golang@sha256:ea30e25680a5470bac02b08bb0e0a735fb75bd0ab7d431b9b95ee0abef362586
ARG RUNTIME_IMAGE=alpine@sha256:c26612752c78b18faacd63c7d50f4592c2e7b0f25e0e20e82bd74e465c57ab0d
# The digests above were resolved from golang:1.27-alpine and
# alpine:3.24.3 (2026-11-18).

FROM ${GO_IMAGE} AS build
WORKDIR /src
# go.mod is copied for its `go` directive (the language version this code
# needs) and nothing else. There is deliberately no `go mod download` step:
# the relay imports the standard library only, so there is no module to fetch
# and the build stays hermetic — the module cache never enters this image, and
# an unreachable module proxy cannot fail a build that needs no modules.
COPY go.mod ./
COPY cmd/wol-relay/ ./cmd/wol-relay/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/wol-relay ./cmd/wol-relay

FROM ${RUNTIME_IMAGE}
RUN apk add --no-cache ca-certificates curl
COPY --from=build /out/wol-relay /usr/local/bin/wol-relay

EXPOSE 8000

# The binary listens on ":8000" by default (WOL_LISTEN overrides it when the
# binary runs directly); compose does not pass WOL_LISTEN — the container and
# both healthchecks are pinned to :8000, and the mapping only changes the HOST
# side.
HEALTHCHECK --interval=10s --timeout=5s --retries=10 \
  CMD curl -f http://localhost:8000/health || exit 1

# Nothing here needs root: the relay owns no files and binds :8000. Compose
# sets the same `user:` for the other services, so this only makes the image
# safe when run directly.
USER 1000:1000

CMD ["/usr/local/bin/wol-relay"]
