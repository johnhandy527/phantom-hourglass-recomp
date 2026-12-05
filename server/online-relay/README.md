# Online Duel relay prototype

This is a transport-neutral room relay prototype for the hosted/self-hosted server direction.

## Status

This server is a **development scaffold**, not yet wired to melonDS or the frontend. It provides TLS-protected room creation/join and opaque, length-prefixed frame forwarding for exactly two peers. It deliberately does not implement LAN discovery, game protocol parsing, matchmaking, persistence, or NAT traversal.

The TCP/TLS stream is useful for proving room lifecycle and cross-platform connectivity, but it is not yet the final low-latency DS Wi-Fi transport. Before connecting it to melonDS, compare its ordering/backpressure behavior with the `MPInterface` callback timing requirements. The eventual transport may need a datagram-preserving relay (for example, an authenticated UDP/ENet-compatible relay) rather than a reliable stream.

## Run

Generate or provide a TLS certificate and private key, then:

```sh
go run . -listen 0.0.0.0:7443 -cert server.crt -key server.key
```

The service refuses to start without TLS certificate/key files. Do not expose it publicly until rate limiting, operational monitoring, abuse controls, and deployment hardening are added.

## Wire protocol

Each client opens a TLS connection and sends one JSON object followed by newline:

- Host: `{"op":"create"}`
- Join: `{"op":"join","code":"<invite-code>"}`

The server replies with one JSON line:

- Host: `{"ok":true,"role":"host","code":"..."}`
- Guest: `{"ok":true,"role":"guest"}`
- Failure: `{"ok":false,"error":"..."}`

After the welcome line, each peer sends frames as a 4-byte unsigned big-endian length followed by 1..65536 opaque bytes. The relay forwards each complete frame to the other peer unchanged. A disconnect closes the room and the other peer's connection.

The invite code is a bearer secret. Share it only with the intended opponent. Codes expire after two hours and are removed when either peer disconnects.
