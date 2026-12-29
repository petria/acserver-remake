# Recovered state machines

## TCP connection

1. A new stream is unconnected and accepts only the `0x3D` connection request.
2. The request reads a `uint16` client version and a GUID. Pickup mode reads the additional name, team, nation, requested car, and password fields.
3. A version other than `0x00CA` receives a `0x42` response containing the server version.
4. An existing car with a matching version receives the recovered `0x41` time-left response when the current session type is zero.
5. A new pickup car is created in server state and receives the recovered `0x3E` handshake.
6. Connected clients can use chat, sector split, P2P, mandatory-pit, damage, tyre-compound, voting, ready, and disconnect paths. Messages listed as partial return `ErrPartialMessage`.

## HTTP booking

The booking session accepts `/SUB|car|skin|name|team|guid|password` and `/UNSUB|guid`. The password field may be omitted when the server has no password. Successful subscription returns `OK,<timeLeft>` and adds a booked car; unsubscription returns `OK` and removes it. Unknown GUIDs return `UNKNOWN GUID`, malformed requests return `SYNTAX_ERROR`, and pickup mode returns `FAILED_PICKUP`. Outside booking, subscription and unsubscription return `CLOSED`. `/CANJOIN|guid` returns `NO` during booking and otherwise returns `YES` only for a known car GUID. Malformed `CANJOIN` requests have an empty response.

The first valid UDP `0x46` update for a TCP client triggers one initial server-state burst in this order: `0x5B`, `0x78`, `0x49`, per-car `0x0D` and `0x0E` pairs, `0x70`, and `0x53`. The burst is not triggered by P2P alone.

## Checksums

The `0x3E` handshake lists the files discovered by the server. The client answers `0x44` with one 16-byte MD5 per listed file and one final car MD5. The payload length is validated before any state is stored. A mismatch broadcasts `<driver> checksum mismatch. Kicked` and sends that driver `0x68`, its session ID, and reason `0x03`; every mismatch is handled independently. Unknown cars and missing car checksum entries disable the car comparison. Missing asset files are omitted from the handshake, matching the original's disabled-check behavior.

## UDP car

1. A car update can associate a single unassigned car with the source UDP endpoint.
2. The first `0x46` update stores the car status, marks the car connected, and records the endpoint.
3. Subsequent updates replace the stored status and are broadcast to other known UDP endpoints.
4. `0x4C` marks the car ready.
5. The server sends `0xF9` containing a server millisecond timestamp and current ping. The first update also sends an immediate `0xF9`, followed by scheduled updates.
6. The client answers with `0xF8` containing the echoed server timestamp and its local timestamp. The server updates ping and time-offset state from that response.

If multiple cars are unassigned, the first-update association is ambiguous and returns `ErrCarNotFound`.

## Sessions

Configured `PRACTICE`, `QUALIFY`, and `RACE` sections are converted into ordered session records. A configured `BOOK` section is placed first and uses public session type zero. The current session supplies the `0x4A` common fields and time-left calculation.

Chat `/admin <password>` authorizes the current TCP connection. An authenticated `/restart_session` resets the session timer, ready flags, and stored lap results, then sends each client a `0x4A` session/grid packet followed by `0x78` weather and an `OK. Restarting session` chat response. `/next_session` uses the same session broadcast path. The trusted UDP plugin `0xD1` message invokes the same commands without a game-chat response. The grid includes entry-list slots up to `MAX_CLIENTS`, including slots without a GUID. Race wait, timed expiration, final-lap, and result-screen transitions have fake-clock coverage. Complete session advancement, race-specific grid generation, and multi-client transition behavior remain partial.

## Error handling

Unknown identifiers return `ErrUnknownMessage`. Known but incomplete layouts return `ErrPartialMessage`. Network listeners log these errors and continue reading later packets. No unknown payload is silently assigned a semantic meaning.
