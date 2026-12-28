# Reconstruction coverage

## Automated verification

- `go test -count=1 ./...`
- `go test -race -count=1 ./...`
- `go vet ./...`
- `go build ./cmd/acserver`
- `go test -coverprofile=/tmp/ac-remake-cover.out ./...`
- `go tool cover -func=/tmp/ac-remake-cover.out`

The suite uses loopback TCP, UDP, and plugin listeners, an automated ACP client,
`httptest`, and temporary configuration fixtures. It does not require the game
client or an original server process. On 2026-12-28, total statement coverage was
92.8%, and every function had at least one automated test.

## Implemented and tested

- ACP primitive readers and writers, including raw strings, rune strings, big rune strings, MD5, and `Vec3f`.
- TCP length-prefix framing and UDP datagram framing with 2048-byte limits.
- Normal and pickup connection request parsing.
- Car update `0x46`, chat `0x47`, sector split `0x58` in both directions, setup `0x52`, DRS `0x53`, sun angle `0x54`, welcome `0x51`, session `0x4A`, ping/time synchronization, P2P, mandatory-pit, and tyre-compound codecs.
- Server-side connection version checks, existing-car acceptance, chat and sector broadcasts, first UDP update association, ready state, and ping response handling.
- Chat-based admin authentication and `/restart_session` and `/next_session` commands through both game chat and UDP plugin `0xD1`, including per-client `0x4A` session/grid and `0x78` weather broadcasts and admin response messages.
- Initial server-state burst after the first valid UDP car update: driver list `0x5B`, weather `0x78`, leaderboard `0x49`, per-car P2P `0x0D` and pit `0x0E`, car settings `0x70`, and DRS `0x53`.
- Per-car P2P state preservation, weather and DRS configuration loading, dynamic handshake values, periodic sun-angle updates, and server `0xF9` plus client `0xF8` time synchronization.
- INI configuration and entry-list parsing, public HTTP `/INFO` information matching the original `JSONServerInfo` schema, entry rendering, authentication prefix checks, and reconfiguration JSON validation.
- Lobby registration and ping client behavior, including the password-presence flag, plus plugin source validation, version response, interval, and basic session controls.
- UDP `0xC8` lobby-check discovery response with the configured HTTP port.

## Partial or unresolved

- The `0x3E` handshake layout is implemented, but the original random-seed, dynamic-grip, weather, and sun-angle generation algorithms are not proven byte-identical.
- Client-to-server `0x49`, checksum lists, kick, car-list responses, damage, voting, client events, and several other dispatch cases.
- Race-specific `0x4A` grid behavior, complete session advancement, and multi-client restart behavior remain partial.
- The observed `0xF9`/`0xF8` directions and layouts are implemented. Exact time-offset and ping calculation still needs longer and multi-client validation.
- Most UDP plugin request and response layouts, and live lobby/network behavior. The original server was confirmed in the game LAN list; remake LAN-list visibility has not yet been confirmed in the game client.
- HTTP `/JSON`, `/SUB`, `/UNSUB`, and `/CANJOIN` return `501 Not Implemented` until their parser behavior is resolved.

## Verification boundary

The module has been built and tested with Go 1.27.5 using unit tests, the race detector, and `go vet`.

The original `acServer` was run with a temporary configuration on TCP/UDP `9600` and HTTP `18081` with `REGISTER_TO_LOBBY=0`. Host-side LAN broadcast discovery and `/INFO` succeeded, and the original server was confirmed in the game LAN list. The rebuilt remake was then run on the same ports. Its `0xC8` discovery response and `/INFO` key set and values matched the original response, apart from the expected variation in `timeleft`.

The rebuilt remake was connected by the Windows x64 game client on 2026-12-28. The live client sent continuous UDP `0x46` car updates and answered the remake's `0xF9` pings with `0xF8` responses. The initial-state burst was verified with a local simulated ACP client against the rebuilt server and compared with the original capture. The live join capture started after that burst, so it does not independently prove every initial burst packet. Full session, race, and multi-client compatibility remains unverified. Lobby registration remains subject to the lobby server's rate limits.

The original server's chat admin sequence was verified with an isolated simulated client: `/admin test-admin` returned `You are now Admin for this server`, and `/restart_session` returned `0x4A`, `0x78`, and `OK. Restarting session`. The remake passed the same isolated sequence with an 18-car grid. A real Windows x64 client also verified the remake's `/admin test-admin` and `/restart_session` sequence on 2026-12-28.

The original UDP plugin `0xD1` admin-command path was also verified with `/restart_session` and `/next_session`. It sends the session and weather updates without a game-chat response. The remake implements that path as well.
