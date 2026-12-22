# Changelog

## Unreleased

## 0.1.1 - 2026-12-22

**Highlights:** Clawgo now stops when a blank option could switch input to stdin or send a transcript to the wrong session.

- Reject blank routing, input and node options before pairing or sending, require both delivery targets, and exit successfully for top-level `--help`.
- Wait seven days before Dependabot proposes new Go module and GitHub Actions versions.

## 0.1.0 - 2026-12-21

**Highlights:** Set a timeout for stalled speech, keep ordinary Telegram mentions out of quick actions, and get the Go crypto/x509 security fix for GO-2026-6809.

- Add an opt-in `-tts-system-timeout` to recover the speech queue from a hung system TTS child while preserving unlimited playback by default. Thanks @SebTardif! (#10)
- Match whole words for Telegram pings so phrases like “shopping on Telegram” reach the bridge as ordinary transcripts.
- Save pairing results to the default state file when `-state` is blank, matching the path used to load it.
- Forward only final speech transcripts to quick actions, voice events, and agent requests. Thanks @SebTardif! (#12)
- Default chat subscriptions to `-session-key`, preserving explicit `-chat-session-key` overrides.
- Download Linux binaries for 64-bit Raspberry Pi and x86-64 systems and check the installed version with `clawgo --version`.
- Deliver buffered bridge frames before reporting disconnects, preventing lost pairing and hello replies, and let bridge readers exit without an error consumer. Thanks @SebTardif! (#9)
- Stop speech queues and cancel active system TTS when the bridge disconnects or the node exits. Thanks @SebTardif! (#7)
- Drain Brabble output before reaping the process and keep stderr flowing with disabled logging or oversized diagnostics, preventing lost transcripts and stalled recognition.
- Treat leading dashes in spoken text as words instead of espeak options. Thanks @SebTardif! (#11)
- Cancel bridge dialing, pairing, and hello waits on SIGINT/SIGTERM. Thanks @SebTardif! (#6)
- Interrupt bridge reconnect backoff promptly on SIGINT/SIGTERM. Thanks @SebTardif! (#5)
- Fix the FIFO transcript example and list only implemented TTS engines in CLI help and documentation.

### Build and security

- Build the release with Go 1.27.5 and updated DNS and networking dependencies. The earlier toolchain updates below are included in this release.
- Build with Go 1.27.3 to include the GO-2026-6809 crypto/x509 security fix while retaining the Go 1.26 minimum.
- Pin CI explicitly to Go 1.27.3 so setup-go cannot select the older language minimum.
- Update networking dependencies and prefer Go 1.27.1 for builds while retaining the Go 1.26 minimum.
