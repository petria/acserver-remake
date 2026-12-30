# ACP wire protocol notes

This document describes the recovered subset of the protocol used by the exact server and x64 Windows client binaries. The machine-readable catalog is `messages.json`.

## Framing

- TCP payloads have a two-byte little-endian length prefix followed by the payload.
- UDP carries one packet per datagram. The first byte is the message identifier.
- The implementation rejects TCP payloads and UDP datagrams larger than 2048 bytes.
- Multi-byte integers and floats are little-endian.

## Primitive values

- `string` is a one-byte byte length followed by raw bytes.
- `stringW` is a one-byte rune count followed by four-byte little-endian rune values.
- `bigStringW` is a two-byte rune count followed by four-byte little-endian rune values.
- An MD5 value is 16 raw bytes.
- `Vec3f` is three consecutive `float32` values.

These are Go rune sequences, not UTF-16 strings.

## Direction-specific messages

The `0x58` client-to-server layout is `splitIndex`, `splitTime`, and `cuts`. The server-to-client layout starts with `sessionID` before those fields.

The server-to-client `0x49` layout contains a count byte and a trailing `float32`. The inspected x64 reader consumes the count but uses the local car vector length plus one as its loop bound. The codec package provides both the wire-count reader and a reader that reproduces that local-count behavior.

The server-to-client `0x4B` layout has no count byte. Its reader therefore requires an external entry count.

The `0x3E` handshake still has an unresolved second trailing `uint32`. The `0xF8` and `0xF9` ping paths also have inconsistent inspected layouts. These items are listed as partial in the catalog.

The UDP `0xC8` lobby-check path returns the same identifier followed by the configured HTTP port as a little-endian `uint16`. This is the recovered LAN discovery response.

## Plugin result and collision notifications

The UDP plugin `0x37` EndSession packet contains a wide string with the saved result filename. The filename is relative to the server working directory and uses forward slashes. It is sent only after the JSON file has been written and closed successfully.

Accepted `0x49` lap packets are sent to handshake-complete game clients and UDP plugins. The plugin layout includes the leaderboard count byte used by stracker.

The game TCP `0x82` client-event packet starts with a little-endian `uint16` event count. A car collision uses subtype `10` and includes the other car ID. An environment collision uses subtype `11` and omits that ID. Both include impact speed, world position and relative position. The reporting car ID comes from the TCP connection. Recovered subtype `12` behavior broadcasts `0x82 0x0C <sessionID> 0x00` without collision fields. Unknown event types are ignored by the server loop rather than rejecting the whole batch.

The UDP plugin `0x82` collision packet contains one uncounted event. It includes the reporting car ID and uses the same collision subtypes and floating-point fields. The server also stores these events in the result JSON `Events` array.

The UDP plugin `0x3C` ProtocolError packet contains a wide string error message. Error responses are sent only after the plugin source has passed validation.

## UDP plugin compatibility checks

The original and remake were compared through isolated loopback plugin listeners. The passing differential scenarios cover startup, exact and zero-padded requests, truncated numeric fields, unknown plugin identifiers, session queries and controls, private and broadcast chat, connected-car notifications, realtime updates, lap completions, collisions, and disconnects.

- Listener startup sends the version response `0x38` followed by the current-session notification `0x32`.
- Plugin requests accept the fixed-size zero-padded datagrams used by the SDK example. Trailing bytes are ignored. Numeric read errors leave zero values, matching the original decoder; unknown plugin identifiers are ignored.
- Private plugin chat `0xCA` sends the game `0x47` message with session ID `0xFF`. A disconnected car is a no-op. Broadcast plugin chat uses the same session ID.
- Realtime `0x35` updates use one global interval and timestamp, with cars emitted in session order for connected cars with a received update.
- An explicit TCP `0x43` disconnect emits plugin `0x34` when the car was connected. TCP EOF unregisters the client without emitting `0x34`.
- An explicit `SESSION_START=0` remains `0.0` in the trailing dynamic-grip float of `0x49`; an unset value retains the default `1.0`. Road temperature is ambient temperature plus the road base and variation.
- Dynamic-track variation uses `RANDOMNESS*(2*Float32()-1)`. Session zero resets from `SESSION_START` and clears the lap counter. Later sessions blend the previous clamped grip using `SESSION_TRANSFER` and apply the same variation. Disabled dynamic track reports grip `1.0`.
- Weather settings are read contiguously from `WEATHER_0` until the first missing section. Updates select a section, draw ambient and road temperatures, draw wind speed when the configured range is positive, draw direction variation when present, and always draw the direction sign. Direction wrapping adds or subtracts 360 once. A parsed configuration without `WEATHER_0` reproduces the original `Intn(0)` panic.

These are targeted compatibility checks, not proof that every plugin race, session-transition, or multi-client edge case is identical.

The executable central loop drains queued UDP and TCP input before session, car, ping, sun-angle, race-start, plugin, and vote steps. This ordering is covered by focused unit tests and the sequential original-versus-remake matrix.

## Administrator chat

The original server accepts `/admin <password>` as a TCP `0x47` chat message and authorizes that connection. A subsequent `/restart_session` resets the current session and sends `0x4A` and `0x78` updates before returning `OK. Restarting session`. `/next_session` uses the same session broadcast path. The trusted UDP plugin `0xD1` message invokes the same commands without a game-chat response. Ordinary chat continues to use the normal broadcast path.

## Authentication plugin

Pickup connections call `AUTH_PLUGIN_ADDRESS` before a car is assigned. Entry-list connections do not make this callback. If the configured address has no scheme, the original prepends `http://`. It appends `GUID` and `PSW` in that order without URL escaping, including an empty `PSW` value. The original does not apply Stracker's `timeout` query parameter to its own HTTP request.

An explicit response beginning with `DENY` rejects the connection. For `DENY|reason`, the original sends a TCP `0x6F` packet containing the wide string `reason` and then closes the connection. Other response bodies and HTTP transport errors retain the original fail-open behavior. The remake covers these cases with synthetic `httptest` callbacks and connection-request tests.

## Connection and gameplay state

The original sends a one-byte TCP rejection before closing the connection for a blacklisted GUID (`0x3B`), a wrong pickup password (`0x3C`), or a full pickup server (`0x45`). When a password is configured, either the server password or admin password is accepted. The admin password also authorizes admin commands. Entry-list connections do not use the pickup password field.

Car-list `0x40` entries contain the five current damage floats. For a start beyond the available cars, the original echoes the requested start, writes the byte-wrapped `len-start` count, and sends no entries. Ordinary chat, sector split, votes, damage, and tyre-compound relays skip clients whose UDP handshake is incomplete; damage and tyre relays also exclude the sender. A client mandatory-pit `0x0E <state>` update is stored and relayed to handshake-complete clients, including the sender, as `0x0E <sessionID> <state>`. The initial per-car pit packet uses the same server layout. An explicit empty TCP `0x43` disconnect sends `0x4D <sessionID>` to the other handshake-complete clients; EOF does not send that notification.

While the numeric session type is BOOK (`0`), a non-pickup connection receives no response and remains available for a retry after the session advances. A display name of `Book` does not make a numerically Practice session booking. Accepted non-pickup connections receive `0x3E`. The `0x41` codec is retained from static evidence, but no normal `0x41` response was observed in the isolated original-server probes.

If a UDP `0x4F` selector does not match the current session type, the server sends the current `0x4A` session packet to that client over TCP. The initial-state burst omits `0x53` when no DRS zones are available. The original accepted repeated and cross-IP UDP `0x4E` association checks in both connection modes, so the remake does not reject those cases.

Valid checksum probes produced no `0x5A` response from the original. The implemented `0x5A` pickup announcement is `0x5A <sessionID> <raw driver name> <raw nation>`; no additional checksum-success announcement is inferred.

## Session grid inversion

A session transition snapshots the current result ranking before installing the next result. When grid inversion is requested, the server moves finished cars ahead of unfinished cars while preserving their relative order. It then applies these recovered bounds.

1. Set `posEnd` to `REVERSED_GRID_RACE_POSITIONS - 1`.
2. Count finished cars whose TCP clients are still connected. If that count is smaller than `posEnd`, set `posEnd` to `connectedFinished - 1`.
3. For each `index` from zero while `index < posEnd`, swap `grid[index]` with `grid[posEnd - index]` when `index` is smaller.
4. Do not clamp an oversized slot count to the grid length. The original panics on an out-of-range swap. The remake preserves that panic and releases its server mutex during unwinding so TCP cleanup cannot deadlock.

Isolated original-versus-remake probes matched two- and three-car grids, partial and full finishers, disconnected finishers, a single inversion slot, and the oversized-slot panic. A race-only configuration with `LOOP_MODE=0` and two reversed-grid positions also matched for one `/next_session` transition. Both servers started another Race with grid `[1, 0, 2, ...]` instead of stopping. Repeated transitions beyond that first one were not tested.

## Status meanings

- `implemented` means the recovered layout has a codec and tests in this module.
- `partial` means some fields, branches, semantics, or transport behavior remain unresolved.
- `unknown` means the inspected evidence does not establish a usable layout.

The catalog is a reconstruction aid, not a claim of complete runtime compatibility.
