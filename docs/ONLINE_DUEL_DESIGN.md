# Online Duel and iOS Development Plan

This document records the implementation plan for the `feature/online-duel-foundation` branch.

## Product target

- Preserve the original Phantom Hourglass Nintendo DS Duel rules and game logic.
- Allow two players to join a private room over the internet.
- Support Windows, Linux, Android, and iOS clients, with mixed-platform matches.
- Keep game data out of the repository and distributable packages. Each player supplies their own supported dump.

## Current repository constraints

The current frontend is an SDL3/C++ application with desktop and Android build paths. The Android application is a Java/Gradle shell around the native SDL frontend. There is no iOS application target or IPA packaging path yet.

The melonDS platform adapter in `runtime/src/melon_platform.cpp` currently implements the `MP_*` and `Net_*` callbacks as no-op stubs. The port notes explain that wireless support was removed, including the prior local-instance/LAN/NAT paths. Therefore, online play cannot be added safely by only adding a lobby UI: the DS wireless transport and its lifecycle must first be restored or replaced with a compatible adapter.

The repository pins melonDS submodule commit `906e9ebb27da8c6a715cd7abab4abfe8a8d29427`. The adapter contract is declared in melonDS `src/Platform.h`; the DS Wi-Fi state machine calls it from `src/Wifi.cpp`. Keep changes isolated and pinned rather than relying on undocumented behavior from a moving upstream revision.

## Protocol audit findings

- The melonDS platform contract defines distinct lifecycle callbacks: `MP_Begin` and `MP_End`.
- Multiplayer frames passed through the `MP_*` callbacks are documented as a 12-byte DS TX header followed by the original 802.11 frame. This is not the Ethernet packet format used by `Net_*`.
- The API separates ordinary packet send/receive from host command, client reply, ACK, host-packet receive, and reply-mask collection. A generic unordered byte relay would not preserve these semantics by itself.
- The Wi-Fi state machine passes `USTimestamp` to send/receive callbacks and uses the returned reply mask and packet lengths to advance its emulated timing/state machine. Timestamp handling and callback return values are protocol-critical.
- In the current port, every `MP_*` callback returns no data/zero and both `Net_*` callbacks are inert. There is no usable local multiplayer backend in this adapter today.
- The submodule contains separate LAN and Netplay sources, but their existence does not prove that they can be wired directly into this port. The actual backend dependencies, initialization requirements, and thread model still need inspection before selecting one.

The upstream melonDS tree at the pinned submodule commit already contains a reusable multiplayer abstraction: `src/net/MPInterface.h` and `MPInterface.cpp`. It defines `Dummy`, `LocalMP`, and `LAN` interface types; `LAN` implements the same command/reply/ACK callbacks and uses ENet with a reliable control channel and a separate MP data channel. The LAN implementation also has a UDP broadcast discovery path, which is LAN-only and cannot be assumed to work across the public internet. The port currently compiles a selected melonDS source list and has no ENet integration, so restoring this path requires auditing and adding ENet to the existing dependency/build setup. A practical route is to reuse the upstream MPInterface/LAN protocol as a starting point, add an internet-safe room/join mechanism (not LAN broadcast discovery), and verify behavior with two local instances before deploying a relay. The full frontend is not required for this abstraction.

## Hosting decision: hosted and self-hosted

Support both deployment modes from one server codebase. The project will publish a hosted service for convenient room-code play, while documenting the same relay as a self-hosted Go service for private communities. The client should expose a server endpoint setting, defaulting to the official hosted endpoint only when that service is actually deployed. No production endpoint or hosted service currently exists.

A first Go TLS room-relay scaffold now lives in `server/online-relay/`. It supports create/join room control messages and bounded opaque frame forwarding for two peers. This is a connectivity prototype only: it is not integrated into the emulator, has not been built or tested in this environment, and TCP/TLS has not been validated against DS Wi-Fi timing. Treat it as a protocol/room-lifecycle spike, not a production transport. Before connecting melonDS, benchmark latency and jitter and decide whether an authenticated UDP/ENet-style datagram relay is required. The service also still needs rate limiting, abuse controls, expiry cleanup, metrics, deployment automation, and interoperability tests.

## Proposed architecture

1. **DS multiplayer adapter (native C++)**
   - Define an explicit host-side interface for starting/stopping a session and sending/receiving DS multiplayer traffic.
   - Adapt melonDS's multiplayer callbacks to that interface.
   - Preserve packet ordering, command/reply/ack semantics, timeout behavior, timestamps, and host/client roles required by the DS protocol.
   - Keep network I/O off the emulation/render thread; use bounded queues and explicit shutdown.
   - Start with local two-instance testing before introducing internet transport.

2. **Online transport**
   - Use a small authoritative room/signaling service for room creation, join codes, player slots, and disconnect cleanup.
   - Relay the DS multiplayer messages between exactly two authenticated room members. The relay should not interpret or rewrite game payloads.
   - Use an encrypted transport (TLS/WSS or an equivalent authenticated channel), random unguessable room credentials, message-size limits, rate limits, and strict two-player room membership.
   - Design for latency and packet loss; do not claim rollback or deterministic lockstep unless the game and emulator have been proven to support it.
   - Keep the transport implementation portable across Windows, Linux, Android, and iOS.

3. **Frontend**
   - Add a compact Online Duel flow: host room, join by code, ready, connecting, playing, disconnected.
   - Keep room/network state outside the game module and expose only the minimum connection status/actions to the UI.
   - Provide a user-visible reconnect/leave path and never silently resume a stale session.

4. **iOS target**
   - Add an iOS CMake/SDL3 build path and an Xcode-compatible app bundle target.
   - Adapt file selection, ROM import, save storage, lifecycle/backgrounding, audio, touch/stylus input, and permissions to iOS.
   - Add signing and IPA export as a documented local/CI packaging step. Signing credentials must remain outside the repository.
   - Validate iPhone/iPad screen layouts and sustained performance before calling the IPA release-ready.

## Milestones and acceptance criteria

### M0 — Source and protocol audit
- Pin and document the melonDS submodule commit.
- Trace every `MP_*` and `Net_*` call site and the DS Duel discovery/handshake/data path.
- Identify which multiplayer backend/API can be reused without changing game behavior.
- Record thread ownership, packet limits, timing assumptions, and shutdown requirements.

**Exit:** a reviewed protocol map and a test plan exist; no speculative protocol changes are made.

### M1 — Local two-instance Duel
- Restore a supported local transport or add a test transport that connects two emulator instances.
- Verify discovery, host/client negotiation, commands, replies, acknowledgements, battle start, gameplay, and clean disconnect.
- Add deterministic packet-trace tests where practical.

**Exit:** two local clients complete a Duel match without relying on the internet service.

### M2 — Online rooms and relay
- Add authenticated room creation/join and a two-peer relay.
- Test same-network, different-network, and mixed desktop/mobile peers.
- Test latency, jitter, packet loss, duplicate delivery, malformed messages, and disconnects.

**Exit:** two clients on separate networks can complete a Duel match with documented network requirements.

### M3 — Android and iOS networking
- Integrate the same transport with Android and iOS lifecycle/network APIs.
- Ensure backgrounding, network changes, and app suspension fail safely.
- Add cross-platform compatibility tests.

**Exit:** desktop-to-Android, desktop-to-iOS, and Android-to-iOS matches work.

### M4 — iOS packaging and release hardening
- Build the app for supported iPhone/iPad architectures.
- Validate ROM import, saves, touch controls, audio, suspend/resume, and thermal/performance behavior.
- Produce a signed IPA using the owner's signing identity; keep certificates and provisioning profiles out of Git.

**Exit:** repeatable IPA build instructions and a tested artifact.

## Engineering guardrails

- Do not commit ROMs, generated game code, save files, signing certificates, provisioning profiles, private keys, or service secrets.
- Keep online services optional; offline single-player must continue working unchanged.
- Keep networking disabled until a session is explicitly joined.
- Bound queues and buffers; validate all remote input before it reaches melonDS.
- Prefer a transport abstraction with unit tests over embedding WebSocket/HTTP logic in the emulator callbacks.
- Preserve GPL-3.0 and third-party notices. Confirm licenses for any added networking dependency.
- Do not describe a milestone as complete until it has been built and tested on the stated platforms.
