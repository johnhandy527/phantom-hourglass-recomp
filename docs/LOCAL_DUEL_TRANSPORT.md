# Local DS Duel Transport: Two-Device Milestone

## Goal

Connect two independent Phantom Hourglass Recomp instances on two physical devices over one local Wi-Fi network, and make the game's original DS multiplayer/Duel protocol work end-to-end. This is the first networking milestone; internet matchmaking, public relay hosting, and iOS packaging are deliberately out of scope.

## Existing integration points

- `runtime/src/melon_platform.cpp` implements melonDS's `Platform::MP_*` callbacks, but all seven multiplayer callbacks currently return empty/no-op results.
- `RecompNDS` is constructed with the owning `RuntimeImpl*` as melonDS `userdata`. The callback can therefore locate the correct runtime-owned transport without relying on process-global state.
- `third_party/CMakeLists.txt` builds a curated `melonds_core` source list. It currently includes `Wifi.cpp` and `WifiAP.cpp`, but not melonDS's `src/net/MPInterface.cpp`, `LocalMP.cpp`, or `LAN.cpp`.
- The pinned melonDS revision is `906e9ebb27da8c6a715cd7abab4abfe8a8d29427`.

## Original protocol semantics to preserve

At the pinned melonDS revision, `Platform.h` exposes these distinct operations:

| Operation | Meaning |
|---|---|
| `MP_Begin` / `MP_End` | Join/leave the multiplayer session |
| `MP_SendPacket` / `MP_RecvPacket` | Regular multiplayer packet |
| `MP_SendCmd` | Host command packet |
| `MP_SendReply` | Client reply, tagged with the sender's AID |
| `MP_SendAck` | Acknowledgement packet |
| `MP_RecvHostPacket` | Client waits for host traffic |
| `MP_RecvReplies` | Host collects replies and returns an AID bitmask |

Do not collapse these into one undifferentiated message queue. In particular, replies must retain their AID and the host's reply collection must honor the supplied AID mask and emulated timestamp window. A disconnect must be observable by the host/client receive paths rather than silently looking like an empty queue.

The upstream LAN implementation wraps multiplayer payloads in `MPPacketHeader`:

- magic `0x4946494E`
- sender ID
- packet type: 0 regular, 1 command, 2 reply, 3 ACK (reply AID is carried in the upper 16 bits)
- payload length
- emulated DS timestamp

The payload passed by `Wifi.cpp` includes the 12-byte DS TX header as well as the 802.11 frame. Keep that payload opaque and byte-exact. The LAN implementation sends multiplayer traffic as unsequenced ENet packets, while player connect/disconnect control messages use reliable ENet delivery. The original LAN code also caps copied regular packet payloads at 2048 bytes and reply payloads at 1024 bytes.

## Proposed first transport

Use a small runtime-owned LAN transport over UDP for multiplayer data, with a separate reliable control path for session join/leave and peer liveness. Initially, one device hosts and one device joins by LAN address/port. This avoids adding internet discovery or a public server to the first test.

The transport boundary should expose the seven existing callback operations directly. Serialize metadata explicitly (fixed-width integers and a documented byte order); do not send a compiler-native C++ struct as a wire format. Preserve packet type, sender/AID, payload length, and emulated timestamp. Keep the DS payload untouched.

UDP data delivery is the closest fit to upstream LAN's unsequenced packet behavior. However, correctness must be demonstrated rather than assumed: measure packet loss, jitter, receive latency, and the game's response to missing/late packets on real devices. The reliable control channel must not make the DS data channel accidentally ordered or head-of-line blocked.

## Implementation sequence

1. Add a runtime-owned transport object and explicit host/join/stop configuration. No socket work should occur from unrelated UI or render callbacks.
2. Wire each `Platform::MP_*` callback to that runtime's transport, preserving all seven operation semantics and callback return conventions.
3. Add a host/join UI or developer command-line configuration sufficient for two-device testing; do not add account login or cloud matchmaking.
4. Add protocol-level unit tests for metadata serialization, packet-type routing, AID/reply-mask handling, timestamp filtering, size limits, and disconnect behavior.
5. Build on desktop and Android, then test two physical devices on one Wi-Fi network with packet/timing logs.
6. Only after local Duel is repeatable should the same transport interface gain an internet relay backend.

## Acceptance criteria

- Two physical devices discover/connect using an explicit LAN host address and join code or equivalent local session token.
- Both instances enter the game's original Duel session; no game-state simulation or custom replacement Duel protocol is used.
- Regular packets, commands, replies, ACKs, host receive, and reply collection are all exercised.
- Disconnect/reconnect does not leave stale peer state or hang the emulation indefinitely.
- Test results include packet counts, loss, latency/jitter observations, and the exact game flow tested.

## Non-goals and cautions

- This document does not claim that networking is implemented or that two devices currently communicate.
- The existing Go TLS relay is a separate internet-relay scaffold; it is not used for this LAN milestone and TCP has not been validated for DS Wi-Fi timing.
- Do not bundle ROM/game data. Users provide their own legally obtained game dump.
- Preserve melonDS's GPL-3.0-or-later license and third-party notices when integrating upstream networking code.

## iPhone + Android implementation decisions

The first physical-device pairing target is iPhone + Android. Keep the transport implementation in shared C++ so the packet protocol and callback behavior are identical on both platforms.

### Socket and connection model

- Use native UDP sockets for the time-sensitive DS multiplayer datagrams and a separate TCP control connection for session setup, orderly leave, and liveness. Do not tunnel the game datagrams through the existing TCP relay.
- Use portable socket APIs behind a small platform wrapper: POSIX sockets on iOS/Android, with a Winsock implementation retained as a later desktop compatibility path. Keep socket ownership and shutdown inside the runtime-owned transport.
- Start with manual host address entry rather than broadcast discovery: the host displays its Wi-Fi IPv4 address and UDP/control ports; the guest enters them. This avoids multicast permissions and discovery complexity during protocol validation.
- Make the host listen on all local interfaces, reject peers other than the single active guest, and validate every datagram's session token, sender, type, length, and timestamp before enqueueing it.
- Do not assume that a successful socket send means the other emulator received the packet. Add sequence/diagnostic counters for testing without imposing reliable ordering on the DS data channel.

### iOS requirements

- Add an iOS application target and packaging path; the current repository has no iOS target and cannot produce an IPA yet.
- Add `NSLocalNetworkUsageDescription` to the iOS app's Info.plist with a clear explanation that local network access connects two players for DS Duel.
- Request local-network access through the app's normal connection flow and handle denial with a useful error. Manual IP entry does not remove Apple's local-network privacy requirement.
- Keep sockets on native worker/control code, not the UI or render callback. Ensure backgrounding, app suspension, and termination close or invalidate the session cleanly.
- Confirm the required signing, provisioning, minimum iOS version, SDL3 iOS integration, and IPA export workflow before claiming an installable IPA.

### Android requirements

- Retain the existing `INTERNET` permission for sockets and check behavior on the project's target SDK (currently 35) and supported Android versions.
- Keep networking independent of the activity lifecycle; explicitly stop the session when the game/runtime exits and handle activity pause/resume without reusing a stale socket.
- Test on two physical devices and account for Wi-Fi client isolation, VPNs, and guest networks that prevent peer-to-peer traffic.

### Cross-platform acceptance sequence

1. Build and run the shared transport unit tests on desktop first, including packet encoding/decoding, malformed datagrams, peer/session validation, queue bounds, and shutdown races.
2. Build the Android native target and add the iOS target before attempting device-to-device validation.
3. On the same ordinary Wi-Fi network, test Android-host/iPhone-guest and iPhone-host/Android-guest. Record local addresses, packet counts, loss, one-way receive timing where measurable, and disconnect behavior.
4. Only after both directions work reliably should the project add automatic Bonjour/mDNS discovery, internet relay integration, or public matchmaking.
