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

The game TCP `0x82` client-event packet starts with a little-endian `uint16` event count. A car collision uses subtype `10` and includes the other car ID. An environment collision uses subtype `11` and omits that ID. Both include impact speed, world position and relative position. The reporting car ID comes from the TCP connection.

The UDP plugin `0x82` collision packet contains one uncounted event. It includes the reporting car ID and uses the same collision subtypes and floating-point fields. The server also stores these events in the result JSON `Events` array.

The UDP plugin `0x3C` ProtocolError packet contains a wide string error message. Error responses are sent only after the plugin source has passed validation.

## Administrator chat

The original server accepts `/admin <password>` as a TCP `0x47` chat message and authorizes that connection. A subsequent `/restart_session` resets the current session and sends `0x4A` and `0x78` updates before returning `OK. Restarting session`. `/next_session` uses the same session broadcast path. The trusted UDP plugin `0xD1` message invokes the same commands without a game-chat response. Ordinary chat continues to use the normal broadcast path.

## Status meanings

- `implemented` means the recovered layout has a codec and tests in this module.
- `partial` means some fields, branches, semantics, or transport behavior remain unresolved.
- `unknown` means the inspected evidence does not establish a usable layout.

The catalog is a reconstruction aid, not a claim of complete runtime compatibility.
