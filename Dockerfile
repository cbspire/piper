# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:26-trixie-slim AS web
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml ./
# Node has no corepack since version 25: install the pnpm that package.json names.
RUN npm install --global "$(node -p 'require("./package.json").packageManager')"
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
COPY web/embed.go web/
COPY --from=web /src/web/dist web/dist
ARG TARGETOS TARGETARCH VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/piper ./cmd/piper

FROM debian:trixie-slim AS runtime
# chromium-sandbox (the setuid helper) is deliberately not installed: the
# sandbox uses user namespaces, which docker/seccomp.json allows.
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates chromium curl tini \
        fonts-liberation fonts-noto-core fonts-noto-cjk fonts-noto-color-emoji \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --uid 10001 --user-group --no-create-home --home-dir /tmp --shell /usr/sbin/nologin piper \
    && install -d -o piper -g piper -m 0700 /data
ENV PIPER_CHROME=/usr/lib/chromium/chromium PIPER_DATA=/data HOME=/tmp
USER 10001:10001
VOLUME /data
EXPOSE 7373

FROM runtime
COPY --from=build /out/piper /usr/local/bin/piper
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD ["curl", "-fsS", "-o", "/dev/null", "http://127.0.0.1:7373/api/health"]
ENTRYPOINT ["tini", "--", "piper"]
