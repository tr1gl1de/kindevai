# syntax=docker/dockerfile:1
# Control Plane image: web UI built and embedded into one static Go binary on a distroless, non-root base.
# KIN-356: both build stages run on the builder's own platform and Go cross-compiles; the final stage only copies files,
# so an image for another platform needs no QEMU.

FROM --platform=$BUILDPLATFORM node:26.15.0-alpine@sha256:86e5f875d14818ce8131f24a3e8936c20694140045b8f03b645e60534852424e AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist/app ./web/dist/app
ARG VERSION=dev
ARG TARGETOS TARGETARCH
# The cache mount keeps ~150 MB of compiler output out of the layer; the last check is that the binary fits the image.
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/ai-platform ./cmd/ai-platform \
 && mkdir -p /out/data \
 && go version -m /out/ai-platform | grep -qw "GOARCH=$TARGETARCH"

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/ai-platform /usr/local/bin/ai-platform
# Owned by the nonroot user so a fresh named volume inherits writable, private permissions.
COPY --from=build --chown=65532:65532 --chmod=0700 /out/data /data
USER 65532:65532
ENV KINDEV_DATA_DIR=/data
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["ai-platform", "health"]
# Listens on all interfaces inside the container; compose.yml publishes it on the host's loopback only.
ENTRYPOINT ["ai-platform"]
CMD ["serve", "--addr", "0.0.0.0:8080", "--data-dir", "/data"]
