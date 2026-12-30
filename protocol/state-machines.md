# Recovered state machines

## TCP connection

1. A new stream is unconnected and accepts only the `0x3D` connection request.
2. The request reads a `uint16` client version and a GUID. Pickup mode reads the additional name, team, nation, requested car, and password fields.
3. A version other than `0x00CA` receives a `0x42` response containing the server version.
4. A blacklisted GUID, wrong pickup password, or full pickup server receives `0x3B`, `0x3C`, or `0x45` respectively, followed by connection closure. A configured server or admin password is accepted.
5. While the numeric session type is zero (BOOK), a non-pickup connection remains open without a response. The client can retry after the session advances. The numeric type, not the display name, controls this decision.
6. A pickup connection with `AUTH_PLUGIN_ADDRESS` configured calls that HTTP endpoint before assigning a car. An explicit `DENY` response produces `0x6F` and closes the stream.
7. A new pickup car, or an accepted non-pickup car outside BOOK, receives the recovered `0x3E` handshake. The recovered `0x41` codec remains partial; isolated original probes did not observe a normal `0x41` connection response.
8. Connected clients can use chat, sector split, P2P, mandatory-pit, damage, tyre-compound, voting, ready, and disconnect paths. Messages listed as partial return `ErrPartialMessage`.

## HTTP booking

The booking session accepts `/SUB|car|skin|name|team|guid|password` and `/UNSUB|guid`. The password field may be omitted when the server has no password. Successful subscription returns `OK,<timeLeft>` and adds a booked car; unsubscription returns `OK` and removes it. Unknown GUIDs return `UNKNOWN GUID`, malformed requests return `SYNTAX_ERROR`, and pickup mode returns `FAILED_PICKUP`. Outside booking, subscription and unsubscription return `CLOSED`. `/CANJOIN|guid` returns `NO` during booking and otherwise returns `YES` only for a known car GUID. Malformed `CANJOIN` requests have an empty response.

The first valid UDP `0x46` update for a TCP client triggers one initial server-state burst in this order: `0x5B`, `0x78`, `0x49`, per-car `0x0D` and `0x0E` pairs, `0x70`, and `0x53` when DRS zones exist. The burst is not triggered by P2P alone.

## Checksums

The `0x3E` handshake lists the files discovered by the server. The client answers `0x44` with one 16-byte MD5 per listed file and one final car MD5. The payload length is validated before any state is stored. A mismatch broadcasts `<driver> checksum mismatch. Kicked` and sends that driver `0x68`, its session ID, and reason `0x03`; every mismatch is handled independently. Unknown cars and missing car checksum entries disable the car comparison. Missing asset files are omitted from the handshake, matching the original's disabled-check behavior.

## UDP car

1. A car update can associate a single unassigned car with the source UDP endpoint.
2. The first `0x46` update stores the car status, marks the car connected, and records the endpoint.
3. Subsequent updates replace the stored status and are broadcast to other known UDP endpoints.
4. `0x4C` marks the car ready.
5. The server sends `0xF9` containing a server millisecond timestamp and current ping. Ping eligibility uses server-relative time: a car is eligible when `serverTime - lastPingTime > 1000`. `lastPingTime` is initialized when the TCP connection is accepted. The central server loop evaluates this threshold in the car-step sequence, without a separate ping ticker. Exact network phase remains timing-sensitive.
6. The client answers with `0xF8` containing the echoed server timestamp and its local timestamp. The server updates ping and time-offset state from that response.
7. A UDP `0x4F` selector different from the current session type sends a targeted `0x4A` response over TCP. Repeated and cross-IP `0x4E` association checks are accepted, matching the original probes.

If multiple cars are unassigned, the first-update association is ambiguous and returns `ErrCarNotFound`.

## Server loop

The executable queues TCP, UDP, and plugin network input. Each server iteration drains UDP before TCP, then performs session, car-connection, ping, sun-angle, race-start, plugin, and vote steps. Enqueueing input does not handle it immediately. The standalone loop helpers remain available for direct-mode tests and focused verification.

## Sessions

Configured `PRACTICE`, `QUALIFY`, and `RACE` sections are converted into ordered session records. A configured `BOOK` section is placed first and uses public session type zero. The current session supplies the `0x4A` common fields and time-left calculation.

Dynamic-track and weather state are updated during initial startup and session transitions. The original consumes random values even when dynamic track is disabled or a weather variation is zero. A parsed INI without `WEATHER_0` panics in the weather update with `invalid argument to Intn`. Synthetic `DefaultConfig` unit fixtures retain their explicit no-weather fallback.

Chat `/admin <password>` authorizes the current TCP connection. An authenticated `/restart_session` resets the session timer, ready flags, and stored lap results, then sends each client a `0x4A` session/grid packet followed by `0x78` weather and an `OK. Restarting session` chat response. `/next_session` uses the same session broadcast path. The trusted UDP plugin `0xD1` message invokes the same commands without a game-chat response. The grid includes entry-list slots up to `MAX_CLIENTS`, including slots without a GUID. Zero-time Practice and Qualify sections are omitted from the session list. Lap-based Race sessions retain `TIME=0`, and a zero result-screen setting uses the 10-second default.

Grid transitions snapshot the previous result ranking before resetting the next result. Reversed-grid inversion compacts finished cars and applies the connected-finisher-aware swap bounds described in `protocol/protocol.md`. An invalid swap intentionally panics like the original. The remake uses panic-safe mutex release in next-session, restart, and session-index paths so deferred TCP unregistration cannot deadlock during unwinding.

Unit tests cover multi-session non-looping inversion and its stop after the inverted race. A separate two-client differential probe confirmed one original-versus-remake transition for a single Race with `LOOP_MODE=0` and reversed-grid positions. Both servers started another inverted Race instead of stopping. Repeated transitions beyond that probe remain unverified. Race wait, timed expiration, final-lap, result-screen transitions, restart, and multi-client restart also have targeted unit or differential coverage. The corrected sequential 26-scenario matrix includes these paths with zero reported semantic and timing differences. Other session edge cases remain partial.

An explicit empty TCP `0x43` disconnect broadcasts `0x4D <sessionID>` to other handshake-complete clients when the car was connected. Socket EOF unregisters the client without emitting `0x4D` or plugin `0x34`.

## Error handling

Unknown identifiers return `ErrUnknownMessage`. Known but incomplete layouts return `ErrPartialMessage`. Network listeners log these errors and continue reading later packets. No unknown payload is silently assigned a semantic meaning.
