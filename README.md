# Clawgo (Go Node)

![Clawgo banner](docs/assets/readme-banner.jpg)

Minimal headless node client for Raspberry Pi / Linux. Connects to the gateway bridge, handles pairing, streams `voice.transcript` events (stdin/FIFO), subscribes to chat, and can speak responses via local TTS.

## Install on Linux

Download `clawgo-linux.tar.gz` and `SHA256SUMS` from the same [GitHub release](https://github.com/openclaw/clawgo/releases). In a new directory with those two files, verify the download and install the binary for your system.

```bash
sha256sum --check --ignore-missing SHA256SUMS &&
  tar -xzf clawgo-linux.tar.gz clawgo-linux-arm64 &&
  install -Dm755 clawgo-linux-arm64 "$HOME/.local/bin/clawgo"
"$HOME/.local/bin/clawgo" --version
```

Use `clawgo-linux-arm64` for 64-bit Raspberry Pi OS. On x86-64 Linux, replace both occurrences with `clawgo-linux-amd64`. The `pair` and `run` commands advertise the installed client version by default. Pass `-version` to either command to override the advertised value.

## Build

Requires Go 1.26 or newer. CI uses the preferred Go 1.27.5 toolchain from `go.mod`. Go downloads it automatically when toolchain switching is enabled and the installed toolchain is older.

```bash
cd clawgo
go build ./cmd/clawgo
```

Cross-compile for Pi:

```bash
GOOS=linux GOARCH=arm64 go build -o /tmp/clawgo-linux-arm64 ./cmd/clawgo
```

## Key flags

| Flag | Description |
| --- | --- |
| `-session-key` | Session for outgoing `voice.transcript` events (default `main`). |
| `-chat-session-key` | Session to subscribe for chat replies (default mirrors `-session-key`). |
| `-chat-subscribe` | Enable chat stream+TTS (default `true`). |
| `-tts-engine` | `system` or `none` (system = `espeak-ng`). |
| `-tts-system-voice` | espeak voice id (default `en-us`). |
| `-tts-system-command` | espeak-compatible executable; receives voice/rate options, `--`, then the utterance. |
| `-tts-system-rate` | Speech rate (wpm). |
| `-tts-system-timeout` | Optional deadline per system TTS utterance (for example `30s`); default `0` allows unlimited playback. |
| `-mdns-service` | Bonjour service type (default `_clawdbot-node._tcp`). |
| `-stdin` | Read transcripts from stdin (pipe/FIFO). |
| `-stdin-file` | Read transcripts from a FIFO/file instead of stdin. |
| `-agent-request` | Send transcripts as `agent.request` (uses agent + deliver). |
| `-deliver` | Deliver agent responses to a provider (requires channel + to). |
| `-deliver-channel` | Delivery provider (telegram/whatsapp/signal/imessage). |
| `-deliver-to` | Delivery destination id. |
| `-quick-actions` | Enable built-in quick actions (default true). A Telegram ping requires the words `ping` and `telegram`, in either order. |
| `-ping-message` | Message used for telegram ping quick action. |
| `-router` | Routing plugin name (default `default`). |

Omit optional target flags to use their defaults. Both commands reject blank session keys, delivery targets, input paths, node identity, discovery and engine settings before opening state or connecting. A blank `-state` still selects the default state file. For values that look like flags, use `-stdin-file=-example` or the equivalent `-flag=value` syntax. Negative numeric IDs work with either syntax. With `-deliver`, supply both `-deliver-channel` and `-deliver-to`.

## Pair

```bash
./clawgo pair \
  -bridge 100.88.46.29:18790 \
  -display-name "Razor Pi"
```

Approve via `clawdbot nodes approve <requestId>`.

## Run with a FIFO and system speech

```bash
mkfifo /tmp/voice.fifo
# in one terminal
./clawgo run \
  -bridge 100.88.46.29:18790 \
  -stdin-file /tmp/voice.fifo \
  -chat-subscribe \
  -tts-engine system
# elsewhere
printf '%s\n' 'hey computer turn on the lights' > /tmp/voice.fifo
```

Clawgo reopens the FIFO when a writer disconnects. Use `-stdin` instead for piped input. By default, Clawgo sends each line as a `voice.transcript` and speaks replies from the outgoing session (`main`) via `espeak-ng`. Set `-chat-session-key` to listen to a different session.

A bridge disconnect or node shutdown cancels pending and active speech. Custom TTS wrappers should use `exec` to run their speech command so cancellation reaches it. Set `-tts-system-timeout` to bound a hung speech command and let the next queued utterance start; choose a duration long enough for healthy speech. The default `0` leaves long utterances uninterrupted.

With `-stt-engine brabble`, only final utterances are routed or sent to the bridge; interim hypotheses do not trigger requests or quick actions.

SIGINT and SIGTERM interrupt reconnect backoff immediately, including when the bridge is unavailable.
They also cancel bridge dialing and pairing/hello waits in `run` and `pair`, closing the connection before exit.

Bridge replies already received are processed before a disconnect is reported, including pairing and hello replies sent immediately before the bridge closes the connection.

Spoken text is passed after `--` so leading dashes are treated as words. Custom `-tts-system-command` wrappers must preserve the option separator when forwarding arguments to espeak-ng.

## systemd example

1. Install the binary as `/home/pi/clawgo`.
2. Create a FIFO owned by the service user at `/home/pi/.cache/clawdbot/voice.fifo`.
3. In `/etc/systemd/system/clawgo.service`, run `/home/pi/clawgo run -stdin-file /home/pi/.cache/clawdbot/voice.fifo` as that user. Set `-bridge` if the gateway runs on another host.

## mDNS advertising

The node advertises `_clawdbot-node._tcp` by default.

```bash
dns-sd -B _clawdbot-node._tcp local.
```

Override to `_clawdbot-bridge._tcp` if you intentionally want it to show up as a gateway beacon:

```bash
./clawgo run -mdns-service _clawdbot-bridge._tcp
```

## Notes
- Node state (`nodeId` and token) lives in `~/.clawdbot/clawgo.json`. A blank `-state` uses this default for both reading and saving.
- Caps default to `voiceWake`; override via `-caps` if you expose more commands.
- Set `bridge.bind: "tailnet"` on the gateway to restrict the bridge to Tailscale.
- Brabble output is drained before its transcript stream closes; stderr diagnostics cannot block recognition when logging is disabled or a diagnostic line is oversized. Nonzero process exits are logged.
