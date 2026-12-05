# cactusTrade watcher (R95): a container that runs Claude Code once an hour against this
# repository to watch the running app, note reliability issues, fix them under `make check`
# and deploy only when nothing is trading. It needs the host's Docker socket and the repository
# mounted at its host path (deploy.sh and compose resolve bind mounts against the host).
FROM node:20.18.0-bookworm-slim AS node
FROM docker:27-cli AS docker

FROM golang:1.26.11-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends \
      git make ca-certificates curl jq procps gzip \
    && rm -rf /var/lib/apt/lists/*
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
 && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
 && npm install -g pnpm@9.15.9
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker /usr/local/libexec/docker/cli-plugins /usr/local/libexec/docker/cli-plugins
RUN go install mvdan.cc/gofumpt@v0.12.0 \
 && go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.8.0 \
 && go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0 \
 && go clean -modcache -cache \
 && npm install -g @anthropic-ai/claude-code@2.1.332
COPY run.sh prompt.md settings.json /watcher/
HEALTHCHECK --interval=5m --timeout=10s CMD /watcher/run.sh health
ENTRYPOINT ["/watcher/run.sh"]
