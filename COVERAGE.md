# Reconstruction coverage

## Automated verification

- `go test -count=1 ./...`
- `go test -race -count=1 ./...`
- `go vet ./...`
- `go build ./cmd/acserver`
- `go test -count=1 -coverpkg=./... -coverprofile=/tmp/ac-remake-cover-all.out ./...`
- `go tool cover -func=/tmp/ac-remake-cover-all.out`
- `go test -count=1 -coverprofile=/tmp/ac-remake-cover-server.out ./internal/server`
- `go tool cover -func=/tmp/ac-remake-cover-server.out`

The full `./...` test, race-detector, vet, and build checks passed again on
2026-12-30. The generated `results/` directory previously had no owner
permissions, so owner read/write/execute permission was restored to allow Go
to scan the module. No result files were modified.
The all-module coverage rerun on 2026-12-30 reported 77.3% of statements with
`-coverpkg=./...`. A separate direct coverage run reported 84.4% in
`internal/server`.

The suite uses loopback TCP, UDP, and plugin listeners, an automated ACP client,
`httptest`, and temporary configuration fixtures. It does not require the game
client for the automated unit suite. Coverage is not a parity proof. On
2026-12-30, 26 isolated ACP differential scenarios completed with the sequential
runner. Every scenario had zero recorded differences. The `grid` and
`restart_ranking` scenarios produced matching timeout errors, and
`reversed_grid_over_slots` produced matching EOF after the original's fatal
panic. The combined report is `/tmp/ac-parity-remake-final-full.json`. Each
server is started immediately before its own scenario so server age and ping
phase do not create false differences. The scenarios cover join, updates, chat,
delayed and immediate
reconnect, multiple clients, car-list pagination, session restart/next-session
with reconnect, lap edges, kick, disconnect, time synchronization, zero-time
session expiration, race start, single-race non-looping inversion, and
reversed-grid partial, full, disconnect, single-slot, and overflow cases.
Original and remake use separate runtime directories with the same read-only
content and system asset links.

## Implemented and tested

- ACP primitive readers and writers, including raw strings, rune strings, big rune strings, MD5, and `Vec3f`.
- TCP length-prefix framing and UDP datagram framing with 2048-byte limits.
- Normal and pickup connection request parsing.
- Pickup connection rejection with the original one-byte `0x3B` blacklist,
  `0x3C` password, and `0x45` full-server responses. The TCP handler sends the
  response before closing the stream and preserves the existing `errors.Is`
  causes. Server and admin passwords are both accepted when configured, and
  the admin password also authorizes admin commands. An empty password
  configuration retains the original accept-any-password behavior.
- Car update `0x46`, chat `0x47`, sector split `0x58` in both directions, setup `0x52`, DRS `0x53`, sun angle `0x54`, welcome `0x51`, session `0x4A`, ping/time synchronization, P2P, mandatory-pit, and tyre-compound codecs.
- Damage `0x56`, tyre-compound relay `0x50`, ordinary chat, sector split, and voting `0x64` through `0x67` use handshake-complete recipients where required by the original. Damage and tyre relays exclude the sender; vote quorum, duplicate handling, expiry actions, and kick votes are covered.
- Server-side connection version checks, existing-car acceptance, chat and sector broadcasts, first UDP update association, ready state, and ping response handling.
- Chat-based admin authentication and the recovered session, kick, ban, ballast, and restrictor commands through both game chat and UDP plugin `0xD1`, including per-client `0x4A` session/grid and `0x78` weather broadcasts and admin response messages.
- Initial server-state burst after the first valid UDP car update: driver list `0x5B`, weather `0x78`, leaderboard `0x49`, per-car P2P `0x0D` and pit `0x0E`, car settings `0x70`, and DRS `0x53` only when DRS zones exist.
- Car-list `0x40` responses include the five stored damage floats. Mandatory-pit `0x0E` updates are stored and relayed to handshake-complete clients as `0x0E <sessionID> <state>`, including the sender, and initial state uses the stored value.
- Car-list pagination preserves the original out-of-range quirk: the requested start is echoed, the count is byte-wrapped `len-start`, and no entries are sent. Zero-time Practice and Qualify sections are omitted, while lap-based Race sessions with `TIME=0` remain present. `RESULT_SCREEN_TIME=0` uses the original 10-second default; nonzero values are preserved.
- Reversed-grid transitions snapshot the previous result ranking, compact finished cars, apply connected-finisher-aware inversion bounds, and preserve the original out-of-range panic. Panic-safe mutex release prevents TCP cleanup from deadlocking while retaining the fatal panic and client EOF in both servers. Differential probes cover two- and three-car grids, partial and full finishers, disconnects, single-slot inversion, oversized slots, and one single-race non-looping transition.
- The complete `0x3E` handshake decoder has round-trip, truncation, and trailing-data tests. Differential comparison decodes dynamic packets and preserves semantic fields instead of hiding their bodies.
- Duplicate-GUID reusable-car selection uses session-ID and map-key ordering. BOOK connection attempts wait for a non-BOOK numeric session type, including when a plugin changes the type independently of the display name. Accepted non-pickup connections receive `0x3E`.
- Explicit TCP `0x43` disconnects broadcast `0x4D` with the departing session ID to other handshake-complete clients. TCP EOF still unregisters without a `0x4D` or plugin `0x34` notification.
- A UDP `0x4F` session selector that differs from the current session sends a targeted `0x4A` current-session response over the client's TCP connection.
- Per-car P2P state preservation, weather and DRS configuration loading, dynamic handshake values, periodic sun-angle updates, and server `0xF9` plus client `0xF8` time synchronization. Ping eligibility uses the original server-relative `lastPingTime > 1000 ms` rule and the configured update rate, with fake-clock boundary tests.
- Legacy server state generation uses a server-owned `math/rand` source seeded with `time.Now().Minute()`. Dynamic-track sessions use the original `2*Float32()-1` variation, session transfer, grip clamps, and lap-counter resets. Weather sections load contiguously from `WEATHER_0`, preserve the original random-draw order, generate wind speed and direction, and wrap direction once by 360 degrees. Parsed configurations without `WEATHER_0` reproduce the original `Intn(0)` panic.
- Raw original-versus-remake captures matched the handshake random seed, dynamic grip, checksum paths, weather, nonzero wind settings, and a later-session transition. Clock-derived fields were excluded from that comparison. Focused unit tests cover the seed-23 random sequence, both grip transition branches, weather section gaps, wind draws, and direction wrapping.
- The executable uses a central server loop for session, car-connection, ping, sun-angle, race-start, plugin, and vote steps. Network readers enqueue work, and the loop drains UDP before TCP. Connection-scoped ping timestamps and strict vote deadlines have focused unit coverage.
- INI configuration and entry-list parsing, public HTTP `/INFO` information matching the original `JSONServerInfo` schema, entry rendering, authentication prefix checks, and reconfiguration JSON validation.
- HTTP booking `/SUB`, `/UNSUB`, and `/CANJOIN`, including pipe-path parsing, booking/fixed/pickup modes, passwords, illegal cars, capacity, entry removal, re-booking, and JSON car state. Original-versus-remake probes matched the tested response bodies and state transitions without trailing newlines.
- Lobby registration and ping client behavior, including the password-presence flag, plus plugin source validation, version response, interval, and basic session controls.
- UDP plugin `0x32`/`0x3B` session packets, `0x33`/`0x34` connection notifications, `0x35` realtime updates, `0x36` car information, `0x39` chat, and `0x3A` client-loaded notifications.
- UDP plugin requests `0xC8` realtime interval, `0xC9` car info, `0xCA` private chat, `0xCB` broadcast chat, `0xCC` session info, `0xCD` session update, `0xCE` kick, `0xCF` next session, `0xD0` restart, and `0xD1` admin commands.
- Pickup `AUTH_PLUGIN_ADDRESS` HTTP authentication with the original query ordering, explicit `DENY` handling, recovered `0x6F` denial packet, and observed fail-open transport behavior. Synthetic `httptest` coverage includes allowed, denied, arbitrary-response, HTTP-error, and connection-error cases.
- Independent Stracker wire-contract tests for session get/set/next/restart, admin kick/ban, connection and chat notifications, lap leaderboard layout, and end-session result JSON notification.
- Optional original-versus-remake Stracker result comparisons for practice and one-lap race JSON, plus a two-client restart scenario. Dynamic timestamps and elapsed total times are excluded from result comparison.
- Original-versus-remake UDP plugin differential scenarios passed on 2026-12-29 for startup, exact and zero-padded requests, truncated numeric fields, unknown IDs, session controls, connected-car notifications, private and broadcast chat, realtime updates, laps, collisions, and explicit versus EOF disconnects. The probes also matched explicit `SESSION_START=0` grip and road-temperature behavior.
- UDP `0xC8` lobby-check discovery response with the configured HTTP port.
- Practice and Qualify expiration, ranked-best-lap delay shortening,
  stationary-car handling, cut-lap behavior, timed-Race target-lap completion,
  handshake-based connection counts, and result-screen advancement have
  fake-clock unit coverage.
- Checksum `0x44` discovery and validation for system and track files, track `.kn5` and `models*.ini` matches, and car `data.acd` or folder hashes. Exact payload lengths, per-position mismatch chat and `0x68 03` kicks, repeated mismatches, missing assets, and disconnected connections have unit coverage. Isolated original-versus-remake probes matched valid, wrong-length, four-mismatch, and missing-asset responses.

## Partial or unresolved

- The original accepts repeated and cross-IP UDP `0x4E` association checks in both pickup and entry-list loopback probes. The remake preserves that behavior. Strict source-IP or repeated-association rejection is not implemented because it would diverge from the observed original.
- Valid checksum probes produced no `0x5A` packet from either server. No checksum-success `0x5A` notification was added without original evidence.
- Immediate EOF/reconnect is covered by the sequential differential matrix. This is a targeted result, not proof for every possible network scheduling interleaving.
- The `0x41` connection-accepted codec is retained from static evidence, but isolated original probes did not observe it on the normal BOOK, Practice, closed-entry-list, duplicate, or post-booking connection paths. The remake does not emit it on those paths.
- The sequential 26-scenario matrix reported zero recorded differences. Non-sequential runs can show phase differences because the second server ages during the first scenario. Exact behavior under arbitrary network delays and longer multi-client sessions remains unproven.

- The `0x3E` handshake layout is implemented. Raw probes now verify the random seed, dynamic grip, and weather generation on the tested startup and transition paths. Sun-angle output remains timing-sensitive, and malformed weather INI validation remains unverified.
- Client event subtype `12` and unknown-event handling are implemented with focused tests. Several other dispatch cases remain partial. Kick, car-list, lap-edge, session-transition, and expiration scenarios are targeted probes, not exhaustive compatibility proof.
- Race wait, timed expiration, final-lap, result-screen transitions, session restart/next-session, and multi-client restart have targeted unit or differential coverage. Additional session edge cases remain partial.
- The observed `0xF9`/`0xF8` directions and layouts are implemented. Exact time-offset and ping calculation still needs longer and multi-client validation.
- Reversed-grid `0x4A` behavior has targeted differential coverage, but exhaustive grid combinations and repeated single-race non-looping transitions remain unverified. Lap, collision, chat, realtime, disconnect, practice/race result, and two-client restart paths have targeted differential coverage but are not exhaustive. Live lobby/network behavior also remains partial. The original server was confirmed in the game LAN list; remake LAN-list visibility has not yet been confirmed in the game client.
- HTTP blacklist handling, connected-car side effects of booking changes, and some occupancy edge cases with blank or duplicate entry-list GUIDs remain unverified. Vote and session combinations outside the recovered central-loop cases remain partial.

## Verification boundary

The module has been built and tested with Go 1.27.5 using unit tests, the race detector, and `go vet`.

On 2026-12-30, isolated original-versus-remake ACP captures matched `TrackGrip`, `RandomSeed`, checksum paths, the initial weather packet, nonzero wind speed and direction, and a Practice-to-Qualify transition. The transition capture matched the later-session dynamic grip and grid. These probes used synthetic ACP clients and shared read-only game assets. Clock-derived handshake and session-delta fields were not treated as parity differences.

The original `acServer` was run with a temporary configuration on TCP/UDP `9600` and HTTP `18081` with `REGISTER_TO_LOBBY=0`. Host-side LAN broadcast discovery and `/INFO` succeeded, and the original server was confirmed in the game LAN list. The rebuilt remake was then run on the same ports. Its `0xC8` discovery response and `/INFO` key set and values matched the original response, apart from the expected variation in `timeleft`.

On 2026-12-28, isolated original-versus-remake HTTP probes also matched `/SUB`, `/UNSUB`, `/CANJOIN`, `/INFO`, and `/JSON` responses for booking, fixed, and pickup cases, including password, illegal-car, full-server, unsubscribe, and re-book sequences. This was a protocol probe, not a Windows x64 client validation of these new HTTP routes.

The rebuilt remake was connected by the Windows x64 game client on 2026-12-28. The live client sent continuous UDP `0x46` car updates and answered the remake's `0xF9` pings with `0xF8` responses. The initial-state burst was verified with a local simulated ACP client against the rebuilt server and compared with the original capture. The live join capture started after that burst, so it does not independently prove every initial burst packet. Full session, race, and multi-client compatibility remains unverified. Lobby registration remains subject to the lobby server's rate limits.

The original server's chat admin sequence was verified with an isolated simulated client: `/admin test-admin` returned `You are now Admin for this server`, and `/restart_session` returned `0x4A`, `0x78`, and `OK. Restarting session`. The remake passed the same isolated sequence with an 18-car grid. A real Windows x64 client also verified the remake's `/admin test-admin` and `/restart_session` sequence on 2026-12-28.

The original UDP plugin `0xD1` admin-command path was also verified with `/restart_session` and `/next_session`. It sends the session and weather updates without a game-chat response. The remake implements that path as well.

On 2026-12-29, the optional loopback differential command passed both plugin scenarios:

```sh
AC_ORIGINAL_BINARY=/mnt/ware/SteamLibrary/steamapps/common/assettocorsa/server/acServer \
AC_REMAKE_BINARY=/tmp/acserver-remake-udp \
go test -count=1 -v ./internal/server \
  -run '^(TestPluginDifferential|TestPluginConnectedDifferential)$'
```

These probes use synthetic clients and temporary configurations. They establish the listed behaviors for the tested paths, not complete original-server compatibility.

The plugin differential scenarios were rerun after the connection and gameplay changes and passed again. Focused original-versus-remake smoke probes also matched the one-byte password rejection, mandatory-pit relay `0x0E <sessionID> <state>`, targeted `0x4A` session response, explicit-disconnect `0x4D <sessionID>`, damage relay, and car-list damage floats.

On 2026-12-29, the Stracker-specific differential run also passed practice and one-lap race result comparisons, the two-client restart scenario, and both existing plugin scenarios. The result comparison excludes only wall-clock timestamps and elapsed total times. Authentication behavior was recovered with isolated original-server probes using synthetic pickup credentials and then covered by the `httptest` cases listed above.

On 2026-12-30, initial session startup was moved before plugin listener startup so the plugin listener emits the original's single version and current-session snapshot without a duplicate `0x32` notification. `TestPluginDifferential` passed three consecutive runs, and the combined booking, plugin, connected-plugin, Stracker result, race result, and multi-client restart differential suite passed. Logs are `/tmp/ac-plugin-startup-order.log` and `/tmp/ac-plugin-stracker-booking-startup-fixed.log`.

The final ACP differential report on 2026-12-30 is `/tmp/ac-parity-remake-final-full.json`. It contains 26 scenarios with zero recorded differences. The `grid` and `restart_ranking` scenarios produced matching timeout errors, and `reversed_grid_over_slots` produced matching EOF after the original's fatal panic. Race-start and time-sync scenarios explicitly required their expected packets. The report was generated after correcting the runner to start each server immediately before its own scenario.

On 2026-12-28, Stracker 3.5.1 was run against an isolated remake instance with synthetic ACP clients. All five then-available live ACP scenarios passed, Stracker parsed the session definitions, and its database contained the synthetic player and `test message` chat row. The capture and database are under `stracker/test-runtime/final-stracker-verification-r37grk4i`. No real player data was used.

The checksum probes used isolated original and remake processes on temporary ports. Valid Magione hashes produced no packets from either server. All four mismatching hashes produced the same four chat frames and four `68 00 03` frames in the same order. Counts zero, one, two, three, and five produced no response from either server, and the empty-asset cases also matched. Folder-only car hashes matched for lowercase files, including the calculated digest. The original's lowercase filename read behavior was also matched for an uppercase-only file, where both servers disabled the car check after the read error.
