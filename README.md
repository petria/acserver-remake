# acServer Go reimplementation

This is a separate, standard-library-only Go module reconstructed from static evidence. It is a partial implementation, not a drop-in replacement for the original server.

## Build and test

```sh
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
go build ./cmd/acserver
```

The tests use loopback TCP, UDP, and plugin listeners, an automated ACP client,
`httptest`, and temporary configuration fixtures. They do not require the game
client or an original server process.

To inspect function and statement coverage:

```sh
go test -coverprofile=/tmp/ac-remake-cover.out ./...
go tool cover -func=/tmp/ac-remake-cover.out
```

## Run locally

From the original server directory, use the new binary with the existing configuration paths:

```sh
/path/to/acserver -c cfg/server_cfg.ini -e cfg/entry_list.ini -platform ''
```

The executable listens on the TCP, UDP, and HTTP ports from `server_cfg.ini`. It does not modify the original `acServer` binary or its configuration files.

When `REGISTER_TO_LOBBY=1`, startup also sends lobby registration and periodic ping requests using the recovered lobby endpoint. Set it to `0` for an isolated local test.

## Layout

- `internal/protocol` contains wire codecs, framing, message types, and tests.
- `internal/config` contains INI and entry-list parsing.
- `internal/server` contains state, TCP/UDP listeners, HTTP handlers, and tests.
- `protocol/messages.json` is the machine-readable message catalog.
- `protocol/state-machines.md` describes recovered state transitions.
- `COVERAGE.md` lists implemented and unresolved behavior.

The original Windows x64 client was used only for static analysis. No live client validation is included in this module.
