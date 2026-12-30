FROM golang:1.27-bookworm AS build

WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" -o /out/acserver ./cmd/acserver

FROM debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/acserver /usr/local/bin/acserver

WORKDIR /server
USER 1001:1001
EXPOSE 9600/tcp 9600/udp 8081/tcp

ENTRYPOINT ["/usr/local/bin/acserver"]
CMD ["-c", "/server/cfg/server_cfg.ini", "-e", "/server/cfg/entry_list.ini"]

HEALTHCHECK --interval=30s --timeout=5s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8081/INFO >/dev/null || exit 1
