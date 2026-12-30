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
go test -count=1 -coverpkg=./... -coverprofile=/tmp/ac-remake-cover-all.out ./...
go tool cover -func=/tmp/ac-remake-cover-all.out
```

## Run locally

From the original server directory, use the new binary with the existing configuration paths:

```sh
/path/to/acserver -c cfg/server_cfg.ini -e cfg/entry_list.ini -platform ''
```

The executable listens on the TCP, UDP, and HTTP ports from `server_cfg.ini`. It does not modify the original `acServer` binary or its configuration files.

Checksum discovery uses the current working directory and standard asset locations. Run from the original server directory when you want the remake to calculate the same file and car checksums. With no assets present, checksum checks are disabled in the same way as the original server.

When `REGISTER_TO_LOBBY=1`, startup also sends lobby registration and periodic ping requests using the recovered lobby endpoint. Set it to `0` for an isolated local test.

## Layout

- `internal/protocol` contains wire codecs, framing, message types, and tests.
- `internal/config` contains INI and entry-list parsing.
- `internal/server` contains state, TCP/UDP listeners, HTTP handlers, and tests.
- `protocol/messages.json` is the machine-readable message catalog.
- `protocol/state-machines.md` describes recovered state transitions.
- `COVERAGE.md` lists implemented and unresolved behavior.

Live game-client observations are recorded in `COVERAGE.md`. The automated tests use synthetic ACP clients and do not require the Windows game client or an original server process.

## ACP test client

The reusable network client and scenario runner are in `internal/testutil/acp`.
They use synthetic identifiers and dummy credentials. Sanitized wire fixtures
are in `internal/testutil/acp/testdata/fixtures.json`.

Run the real-socket remake scenarios with:

```sh
go test -count=1 ./internal/server -run '^TestACPScenarios$'
```

Run the same scenarios against an already running remake server:

```sh
export ACP_LIVE_TCP=127.0.0.1:29600
export ACP_LIVE_UDP=29600
go test -count=1 -v ./internal/testutil/acp -run '^TestLiveServerScenarios$'
```

The live test is skipped unless both address variables are set. It uses synthetic
identifiers and the dummy admin password `test-admin`.

Run the optional original-versus-remake differential test with:

```sh
export AC_ORIGINAL_BINARY=/path/to/acServer
export AC_REMAKE_BINARY=/path/to/acserver
export AC_TEST_CONFIG=/path/to/server_cfg.ini
export AC_TEST_ENTRY_LIST=/path/to/entry_list.ini
go test -count=1 ./internal/server -run '^TestACPDifferential$'
```

To run only selected scenarios, set a comma-separated `AC_TEST_SCENARIOS`
filter, for example:

```sh
AC_TEST_SCENARIOS=race_start,time_sync go test -count=1 -v ./internal/server -run '^TestACPDifferential$'
```

Run the optional UDP-plugin differential scenarios with:

```sh
export AC_ORIGINAL_BINARY=/path/to/acServer
export AC_REMAKE_BINARY=/path/to/acserver
go test -count=1 -v ./internal/server -run '^(TestPluginDifferential|TestPluginConnectedDifferential)$'
```

These tests start isolated loopback servers and compare startup, padded and truncated plugin requests, session controls, chat, realtime updates, laps, collisions, and disconnect notifications. They use synthetic identifiers and are skipped unless both binary variables are set.

The Stracker contract tests use an independent ACSP decoder and synthetic clients. They cover session controls, admin kick/ban, connection and chat events, lap leaderboards, and end-session JSON notification without requiring the game client.

Additional optional differential tests compare practice and race result JSON and a two-client restart sequence:

```sh
export AC_ORIGINAL_BINARY=/path/to/acServer
export AC_REMAKE_BINARY=/path/to/acserver
go test -count=1 -v ./internal/server -run '^(TestStrackerResultDifferential|TestStrackerRaceResultDifferential|TestStrackerMultiClientRestartDifferential)$'
```

The race result test takes about 45 seconds because the original enforces a 20-second minimum race wait for each server process.

The differential runner starts fresh processes for each scenario and writes a
sanitized JSON report to `test-results/acp-differential.json`. Set
`AC_TEST_REPORT` to choose another path. Generated reports are ignored by Git.

The ACP scenarios include asynchronous ping, race-start, and reconnect traffic.
The comparator preserves per-client causal order and reports asynchronous UDP
race-start, ping, and time-sync differences separately. Delayed reconnect is a
strict scenario; immediate EOF/reconnect remains a separate diagnostic because
the original can select another pickup slot before processing EOF. A differential
report is evidence for the observed run, not a complete parity proof; see
`COVERAGE.md` for the current limits.

## Docker and test-server deployment

The repository includes a multi-stage Linux/AMD64 Dockerfile and a Compose file.
The image contains only the server binary and runtime dependencies. Assetto
Corsa configuration and game assets are supplied by the host mount
`/home/hokan/acserver`, which is mounted at `/server` in the container.
The Compose file uses host networking so a host-installed Stracker can receive
the UDP plugin on `127.0.0.1`. The server's TCP, UDP, and HTTP listeners are
then managed by the host firewall.

Build and validate the image locally with:

```sh
docker build -t acserver-remake:local .
docker compose -f docker-compose.yml config --quiet
```

The GitHub Actions workflow runs the Go checks, builds the image, and pushes
commit-SHA and `latest` tags to GHCR after a successful `main` build. The test
deployment uses the commit-SHA tag so the server runs the exact tested build.
Pull requests build the image without pushing or deploying it.
The jobs use the online `shared-ai` self-hosted runner, matching the reference
bot project's deployment model.

The test environment requires these GitHub secrets:

- `VM_HOST` set to `new.airiot.fi`
- `VM_USER` set to `hokan`
- `VM_SSH_KEY` containing the private key for the dedicated CI keypair

The deployment job uses the automatic `GITHUB_TOKEN` with `packages: read` for
the GHCR pull. No separate registry token is stored.

Before the first deployment, populate `/home/hokan/acserver` with
`cfg/server_cfg.ini`, `cfg/entry_list.ini`, and the required `content` and
`system` directories. The deployment script checks these files and requires
TCP/UDP `9600` and HTTP `8081` in the server configuration. It does not copy or
overwrite game assets.

Deployment installs `/etc/systemd/system/acserver-remake.service`, opens the
required UFW ports, pulls the image as `hokan`, and restarts the service. The
service can be managed directly with:

```sh
sudo systemctl start acserver-remake
sudo systemctl stop acserver-remake
sudo systemctl restart acserver-remake
sudo systemctl status acserver-remake
journalctl -u acserver-remake -f
```

After deployment, the HTTP information endpoint is available at
http://new.airiot.fi:8081/INFO. Lobby visibility additionally requires
`REGISTER_TO_LOBBY=1` in the mounted server configuration.
