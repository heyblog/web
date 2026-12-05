# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183

FROM heyblog-builder:local AS builder

WORKDIR /workspace

COPY . .

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    mise run //apps/api:build

FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS runner

WORKDIR /app

RUN apt-get update \
    && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder --chown=10001:10001 /workspace/apps/api/dist/heyblog-api /app/heyblog-api
COPY --from=builder --chown=10001:10001 --chmod=0444 /workspace/apps/api/config/default.yaml /app/config/default.yaml

RUN install -d -m 0750 -o 10001 -g 10001 /var/log/heyblog/api

LABEL org.opencontainers.image.title="HeyBlog API"

USER 10001:10001

EXPOSE 10201

VOLUME ["/var/log/heyblog/api"]

HEALTHCHECK --interval=15s --timeout=5s --retries=6 \
  CMD ["/app/heyblog-api", "--healthcheck"]

STOPSIGNAL SIGTERM

ENTRYPOINT ["/app/heyblog-api"]
