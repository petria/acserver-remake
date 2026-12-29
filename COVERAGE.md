# Reconstruction coverage

## Automated verification

- `go test -count=1 ./...`
- `go test -race -count=1 ./...`
- `go vet ./...`
- `go build ./cmd/acserver`
- `go test -count=1 -coverpkg=./... -coverprofile=/tmp/ac-remake-cover-all.out ./...`
- `go tool cover -func=/tmp/ac-remake-cover-all.out`

The full `./...` commands are currently blocked by the existing `results/`
directory permissions. The focused server, protocol, and config packages were
tested with the race detector and vetted on 2026-12-28.

The suite uses loopback TCP, UDP, and plugin listeners, an automated ACP client,
`httptest`, and temporary configuration fixtures. It does not require the game
client or an original server process. Coverage is not a parity proof. On
2026-12-28, all five isolated ACP differential scenarios passed when the remake
runtime directory exposed the same content and system asset links as the
original runtime directory.

## Implemented and tested

- ACP primitive readers and writers, including raw strings, rune strings, big rune strings, MD5, and `Vec3f`.
- TCP length-prefix framing and UDP datagram framing with 2048-byte limits.
- Normal and pickup connection request parsing.
- Car update `0x46`, chat `0x47`, sector split `0x58` in both directions, setup `0x52`, DRS `0x53`, sun angle `0x54`, welcome `0x51`, session `0x4A`, ping/time synchronization, P2P, mandatory-pit, and tyre-compound codecs.
- Damage `0x56`, tyre-compound relay `0x50`, and voting `0x64` through `0x67`, including sender-excluded damage/tyre relays, vote quorum and duplicate handling, expiry actions, and kick votes.
- Server-side connection version checks, existing-car acceptance, chat and sector broadcasts, first UDP update association, ready state, and ping response handling.
- Chat-based admin authentication and the recovered session, kick, ban, ballast, and restrictor commands through both game chat and UDP plugin `0xD1`, including per-client `0x4A` session/grid and `0x78` weather broadcasts and admin response messages.
- Initial server-state burst after the first valid UDP car update: driver list `0x5B`, weather `0x78`, leaderboard `0x49`, per-car P2P `0x0D` and pit `0x0E`, car settings `0x70`, and DRS `0x53`.
- Per-car P2P state preservation, weather and DRS configuration loading, dynamic handshake values, periodic sun-angle updates, and server `0xF9` plus client `0xF8` time synchronization.
- INI configuration and entry-list parsing, public HTTP `/INFO` information matching the original `JSONServerInfo` schema, entry rendering, authentication prefix checks, and reconfiguration JSON validation.
- HTTP booking `/SUB`, `/UNSUB`, and `/CANJOIN`, including pipe-path parsing, booking/fixed/pickup modes, passwords, illegal cars, capacity, entry removal, re-booking, and JSON car state. Original-versus-remake probes matched the tested response bodies and state transitions without trailing newlines.
- Lobby registration and ping client behavior, including the password-presence flag, plus plugin source validation, version response, interval, and basic session controls.
- UDP plugin `0x32`/`0x3B` session packets, `0x33`/`0x34` connection notifications, `0x35` realtime updates, `0x36` car information, `0x39` chat, and `0x3A` client-loaded notifications.
- UDP plugin requests `0xC8` realtime interval, `0xC9` car info, `0xCA` private chat, `0xCB` broadcast chat, `0xCC` session info, `0xCD` session update, `0xCE` kick, `0xCF` next session, `0xD0` restart, and `0xD1` admin commands.
- UDP `0xC8` lobby-check discovery response with the configured HTTP port.
- Practice and Qualify expiration, ranked-best-lap delay shortening,
  stationary-car handling, cut-lap behavior, timed-Race target-lap completion,
  handshake-based connection counts, and result-screen advancement have
  fake-clock unit coverage.
- Checksum `0x44` discovery and validation for system and track files, track `.kn5` and `models*.ini` matches, and car `data.acd` or folder hashes. Exact payload lengths, per-position mismatch chat and `0x68 03` kicks, repeated mismatches, missing assets, and disconnected connections have unit coverage. Isolated original-versus-remake probes matched valid, wrong-length, four-mismatch, and missing-asset responses.

## Partial or unresolved

- The `0x3E` handshake layout is implemented, but the original random-seed, dynamic-grip, weather, and sun-angle generation algorithms are not proven byte-identical.
- Some client-to-server `0x49` edge cases, kick, car-list responses, client events, and several other dispatch cases remain partial.
- Race wait, timed expiration, final-lap, and result-screen transitions have fake-clock coverage. Complete session advancement, race-specific `0x4A` grid behavior, and multi-client restart behavior remain partial.
- The observed `0xF9`/`0xF8` directions and layouts are implemented. Exact time-offset and ping calculation still needs longer and multi-client validation.
- UDP plugin lap-completion, collision, end-session, protocol-error, and some race/session edge cases remain partial. Live lobby/network behavior also remains partial. The original server was confirmed in the game LAN list; remake LAN-list visibility has not yet been confirmed in the game client.
- HTTP blacklist handling, connected-car side effects of booking changes, and some occupancy edge cases with blank or duplicate entry-list GUIDs remain unverified. The 10 ms vote-loop interval is an implementation choice; exact original loop timing is not proven.

## Verification boundary

The module has been built and tested with Go 1.27.5 using unit tests, the race detector, and `go vet`.

The original `acServer` was run with a temporary configuration on TCP/UDP `9600` and HTTP `18081` with `REGISTER_TO_LOBBY=0`. Host-side LAN broadcast discovery and `/INFO` succeeded, and the original server was confirmed in the game LAN list. The rebuilt remake was then run on the same ports. Its `0xC8` discovery response and `/INFO` key set and values matched the original response, apart from the expected variation in `timeleft`.

On 2026-12-28, isolated original-versus-remake HTTP probes also matched `/SUB`, `/UNSUB`, `/CANJOIN`, `/INFO`, and `/JSON` responses for booking, fixed, and pickup cases, including password, illegal-car, full-server, unsubscribe, and re-book sequences. This was a protocol probe, not a Windows x64 client validation of these new HTTP routes.

The rebuilt remake was connected by the Windows x64 game client on 2026-12-28. The live client sent continuous UDP `0x46` car updates and answered the remake's `0xF9` pings with `0xF8` responses. The initial-state burst was verified with a local simulated ACP client against the rebuilt server and compared with the original capture. The live join capture started after that burst, so it does not independently prove every initial burst packet. Full session, race, and multi-client compatibility remains unverified. Lobby registration remains subject to the lobby server's rate limits.

The original server's chat admin sequence was verified with an isolated simulated client: `/admin test-admin` returned `You are now Admin for this server`, and `/restart_session` returned `0x4A`, `0x78`, and `OK. Restarting session`. The remake passed the same isolated sequence with an 18-car grid. A real Windows x64 client also verified the remake's `/admin test-admin` and `/restart_session` sequence on 2026-12-28.

The original UDP plugin `0xD1` admin-command path was also verified with `/restart_session` and `/next_session`. It sends the session and weather updates without a game-chat response. The remake implements that path as well.

On 2026-12-28, Stracker 3.5.1 was run against an isolated remake instance with synthetic ACP clients. All five live ACP scenarios passed, Stracker parsed the session definitions, and its database contained the synthetic player and `test message` chat row. The capture and database are under `stracker/test-runtime/final-stracker-verification-r37grk4i`. No real player data was used.

The checksum probes used isolated original and remake processes on temporary ports. Valid Magione hashes produced no packets from either server. All four mismatching hashes produced the same four chat frames and four `68 00 03` frames in the same order. Counts zero, one, two, three, and five produced no response from either server, and the empty-asset cases also matched. Folder-only car hashes matched for lowercase files, including the calculated digest. The original's lowercase filename read behavior was also matched for an uppercase-only file, where both servers disabled the car check after the read error.
