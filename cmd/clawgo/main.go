package main

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/clawdbot/clawgo/internal/routing"
	_ "github.com/clawdbot/clawgo/internal/routing/policy/default"
	"github.com/clawdbot/clawgo/modules/audio"
	"github.com/clawdbot/clawgo/modules/stt"

	"github.com/grandcat/zeroconf"
)

const clientVersion = "0.1.0"

type NodeState struct {
	NodeID      string `json:"nodeId"`
	Token       string `json:"token,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
}

type BridgeClient struct {
	conn      net.Conn
	mu        sync.Mutex
	logf      func(string, ...any)
	done      chan struct{}
	frames    chan map[string]any
	readErr   error // Read only after frames closes.
	closeOnce sync.Once
}

type NodeConfig struct {
	BridgeAddr       string
	StatePath        string
	NodeID           string
	DisplayName      string
	Platform         string
	Version          string
	DeviceFamily     string
	ModelIdentifier  string
	Caps             []string
	Commands         []string
	Permissions      map[string]bool
	PairSilent       bool
	SessionKey       string
	PingInterval     time.Duration
	StdinMode        bool
	MDNSEnabled      bool
	MDNSService      string
	MDNSDomain       string
	MDNSName         string
	ChatSessionKey   string
	ChatSubscribe    bool
	AgentRequest     bool
	Deliver          bool
	DeliverChannel   string
	DeliverTo        string
	TTSEngine        string
	TTSSystemVoice   string
	TTSSystemRate    int
	TTSSystemCommand string
	TTSSystemTimeout time.Duration
	StdinPath        string
	QuickActions     bool
	QuickPingMessage string
	RoutingPlugin    string
	STTEngine        string
	STTCommand       string
	STTArgs          string
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	cmd := os.Args[1]
	switch cmd {
	case "--version":
		fmt.Println("clawgo", clientVersion)
	case "-h", "--help":
		usage()
	case "pair", "run":
		cfg, err := parseFlags(cmd, os.Args[2:])
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if cmd == "pair" {
			err = runPair(cfg)
		} else {
			err = runNode(cfg)
		}
		if err != nil {
			fatal(err)
		}
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `Usage: clawgo <pair|run> [flags]
       clawgo --version

Common flags:
  -bridge          Bridge host:port (default 127.0.0.1:18790)
  -state           Path to node state JSON (default ~/.clawdbot/clawgo.json)
  -node-id         Override node id (default derived from hostname)
  -display-name    Friendly display name (default hostname)
  -platform        Platform label (default linux)
  -version         Override the client version sent to the bridge
  -device-family   Device family (default raspi or linux)
  -model-identifier Model identifier override
  -caps            Comma-separated caps (default voiceWake)
  -commands        Comma-separated commands (default none)
  -permissions     Comma-separated permission keys to advertise (true)
  -pair-silent     Request silent pairing (if supported by gateway)
  -session-key     Session key for voice.transcript (default main)
  -chat-session-key Session key for chat.subscribe (default mirrors -session-key)
  -chat-subscribe  Subscribe to chat stream for TTS (default true)
  -agent-request   Send agent.request instead of voice.transcript
  -deliver         Deliver agent response to a channel
  -deliver-channel Channel for delivery (telegram|whatsapp|signal|imessage)
  -deliver-to      Destination id (e.g. telegram chat id)
  -tts-engine      TTS engine (system, none)
  -tts-system-voice Voice id for system TTS (default en-us)
  -tts-system-rate Speech rate for system TTS (default 180)
  -tts-system-command Binary for system TTS (default espeak-ng)
  -tts-system-timeout Optional deadline for one system TTS child (default 0, unlimited)
  -stdin           Read stdin lines and send voice.transcript events
  -stdin-file      Read lines from a file/FIFO instead of stdin
  -ping-interval   Ping interval (default 30s)
  -quick-actions   Enable built-in quick actions (default true)
  -router          Routing plugin name (default default)
  -stt-engine      STT engine (line, brabble)
  -stt-command     STT command for brabble (default brabble)
  -stt-args        STT args for brabble (space-separated)
  -ping-message    Message used for telegram ping quick action (default "Ping.")
  -mdns            Advertise mDNS presence (default true)
  -mdns-service    mDNS service type (default _clawdbot-node._tcp)
  -mdns-domain     mDNS domain (default local.)
  -mdns-name       mDNS instance name override`)
}

func parseFlags(cmd string, args []string) (NodeConfig, error) {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	bridge := fs.String("bridge", "127.0.0.1:18790", "bridge host:port")
	defaultPath := defaultStatePath()
	state := fs.String("state", defaultPath, "path to node state JSON")
	nodeID := fs.String("node-id", "", "override node id")
	displayName := fs.String("display-name", "", "display name")
	platform := fs.String("platform", "linux", "platform label")
	version := fs.String("version", clientVersion, "client version string")
	deviceFamily := fs.String("device-family", "", "device family")
	modelIdentifier := fs.String("model-identifier", "", "model identifier")
	caps := fs.String("caps", "voiceWake", "comma-separated caps")
	commands := fs.String("commands", "", "comma-separated commands")
	permissions := fs.String("permissions", "", "comma-separated permission keys")
	pairSilent := fs.Bool("pair-silent", false, "request silent pairing")
	sessionKey := fs.String("session-key", "main", "session key for voice.transcript")
	chatSessionKey := fs.String("chat-session-key", "", "session key for chat.subscribe (default mirrors -session-key)")
	chatSubscribe := fs.Bool("chat-subscribe", true, "subscribe to chat events for TTS")
	agentRequest := fs.Bool("agent-request", false, "send agent.request instead of voice.transcript")
	deliver := fs.Bool("deliver", false, "deliver agent response to channel")
	deliverChannel := fs.String("deliver-channel", "", "deliver channel (telegram|whatsapp|signal|imessage)")
	deliverTo := fs.String("deliver-to", "", "deliver destination id")
	ttsEngine := fs.String("tts-engine", "system", "TTS engine (system, none)")
	ttsSystemVoice := fs.String("tts-system-voice", "en-us", "voice id for system TTS")
	ttsSystemRate := fs.Int("tts-system-rate", 180, "speech rate for system TTS")
	ttsSystemCommand := fs.String("tts-system-command", "espeak-ng", "binary for system TTS")
	ttsSystemTimeout := fs.Duration("tts-system-timeout", 0, "optional deadline for one system TTS child; 0 keeps unlimited healthy speech")
	stdinMode := fs.Bool("stdin", false, "read stdin lines for voice.transcript")
	stdinFile := fs.String("stdin-file", "", "read input lines from file/FIFO")
	pingInterval := fs.Duration("ping-interval", 30*time.Second, "ping interval")
	quickActions := fs.Bool("quick-actions", true, "enable built-in quick actions")
	quickPingMessage := fs.String("ping-message", "Ping.", "message used for telegram ping quick action")
	router := fs.String("router", "default", "routing plugin name")
	sttEngine := fs.String("stt-engine", "line", "STT engine (line, brabble)")
	sttCommand := fs.String("stt-command", "brabble", "STT command for brabble")
	sttArgs := fs.String("stt-args", "", "STT args for brabble (space-separated)")
	mdnsEnabled := fs.Bool("mdns", true, "advertise mDNS presence")
	mdnsService := fs.String("mdns-service", "_clawdbot-node._tcp", "mDNS service type")
	mdnsDomain := fs.String("mdns-domain", "local.", "mDNS domain")
	mdnsName := fs.String("mdns-name", "", "mDNS instance name override")
	if err := validateTargets(fs, args); err != nil {
		return NodeConfig{}, err
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(os.Stderr)
			fs.Usage()
		}
		return NodeConfig{}, err
	}
	if fs.NArg() != 0 {
		return NodeConfig{}, fmt.Errorf("%s takes flags only", cmd)
	}
	if *deliver && (*deliverChannel == "" || *deliverTo == "") {
		return NodeConfig{}, errors.New("-deliver requires -deliver-channel and -deliver-to")
	}

	family := strings.TrimSpace(*deviceFamily)
	if family == "" {
		family = cmp.Or(detectDeviceFamily(), "linux")
	}

	cfg := NodeConfig{
		BridgeAddr:       strings.TrimSpace(*bridge),
		StatePath:        cmp.Or(strings.TrimSpace(*state), defaultPath),
		NodeID:           strings.TrimSpace(*nodeID),
		DisplayName:      strings.TrimSpace(*displayName),
		Platform:         strings.TrimSpace(*platform),
		Version:          strings.TrimSpace(*version),
		DeviceFamily:     family,
		ModelIdentifier:  strings.TrimSpace(*modelIdentifier),
		Caps:             splitCSV(*caps),
		Commands:         splitCSV(*commands),
		Permissions:      permissionsFromString(*permissions),
		PairSilent:       *pairSilent,
		SessionKey:       strings.TrimSpace(*sessionKey),
		StdinMode:        *stdinMode,
		PingInterval:     *pingInterval,
		MDNSEnabled:      *mdnsEnabled,
		MDNSService:      strings.TrimSpace(*mdnsService),
		MDNSDomain:       strings.TrimSpace(*mdnsDomain),
		MDNSName:         strings.TrimSpace(*mdnsName),
		ChatSessionKey:   strings.TrimSpace(*chatSessionKey),
		ChatSubscribe:    *chatSubscribe,
		AgentRequest:     *agentRequest,
		Deliver:          *deliver,
		DeliverChannel:   strings.TrimSpace(*deliverChannel),
		DeliverTo:        strings.TrimSpace(*deliverTo),
		TTSEngine:        strings.TrimSpace(*ttsEngine),
		TTSSystemVoice:   strings.TrimSpace(*ttsSystemVoice),
		TTSSystemRate:    *ttsSystemRate,
		TTSSystemCommand: strings.TrimSpace(*ttsSystemCommand),
		TTSSystemTimeout: *ttsSystemTimeout,
		StdinPath:        strings.TrimSpace(*stdinFile),
		QuickActions:     *quickActions,
		QuickPingMessage: strings.TrimSpace(*quickPingMessage),
		RoutingPlugin:    strings.TrimSpace(*router),
		STTEngine:        strings.TrimSpace(*sttEngine),
		STTCommand:       strings.TrimSpace(*sttCommand),
		STTArgs:          strings.TrimSpace(*sttArgs),
	}
	if cfg.ChatSessionKey == "" {
		cfg.ChatSessionKey = cfg.SessionKey
	}
	return cfg, nil
}

// Check each occurrence before flag.Parse consumes the next option as a
// string value or a repeated flag overwrites an earlier blank.
func validateTargets(fs *flag.FlagSet, args []string) error {
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		f := fs.Lookup(name)
		if f == nil || !strings.HasPrefix(args[i], "-") {
			break // Let flag.Parse handle help, unknown flags and positional arguments.
		}
		// Only booleans never take a separate argument.
		kind := f.Value.(flag.Getter).Get()
		if _, ok := kind.(bool); ok {
			continue
		}
		if !inline {
			i++
			if i == len(args) {
				return fmt.Errorf("-%s requires a value", name)
			}
			value = args[i]
		}
		if _, ok := kind.(string); !ok {
			continue
		}
		freeText := name == "stt-args" || name == "ping-message"
		if !freeText && name != "state" && strings.TrimSpace(value) == "" {
			return fmt.Errorf("-%s requires a non-blank value", name)
		}
		if !inline && len(value) > 1 && value[0] == '-' && (value[1] < '0' || value[1] > '9') {
			next, _, _ := strings.Cut(strings.TrimLeft(value, "-"), "=")
			if freeText && fs.Lookup(next) == nil && next != "help" && next != "h" {
				continue
			}
			return fmt.Errorf("-%s requires a value (use -%s=value for a leading dash)", name, name)
		}
	}
	return nil
}

func runPair(cfg NodeConfig) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	state, err := loadOrInitState(cfg)
	if err != nil {
		return err
	}
	client, err := connectBridge(ctx, cfg.BridgeAddr)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer client.Close()

	client.logf("connected to bridge %s", cfg.BridgeAddr)
	return pair(ctx, client, cfg, state)
}

func pair(ctx context.Context, client *BridgeClient, cfg NodeConfig, state *NodeState) error {
	if err := sendPairRequest(client, cfg, state); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	token, err := waitForPair(ctx, client)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	state.Token = token
	if err := saveState(cfg.StatePath, state); err != nil {
		return err
	}
	client.logf("paired ok; token saved to %s", cfg.StatePath)
	return nil
}

func runNode(cfg NodeConfig) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	logf := func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }

	state, err := loadOrInitState(cfg)
	if err != nil {
		return err
	}
	var transcriptCh <-chan stt.Transcript
	engineName := cmp.Or(cfg.STTEngine, "line")
	switch engineName {
	case "line":
		if cfg.StdinMode || cfg.StdinPath != "" {
			var capture audio.Capture
			if cfg.StdinPath != "" {
				capture = audio.NewLineCaptureFromPath(cfg.StdinPath, logf)
			} else {
				capture = audio.NewLineCapture("stdin", os.Stdin, logf)
			}
			frames, err := capture.Start(ctx)
			if err != nil {
				return err
			}
			engine := stt.NewLineEngine()
			transcriptCh, err = engine.Transcribe(ctx, frames, stt.Options{})
			if err != nil {
				return err
			}
			logf("stt: %s capture=%s", engine.Name(), capture.Name())
		}
	case "brabble":
		engine := stt.NewBrabbleEngine(stt.BrabbleConfig{
			Command: cfg.STTCommand,
			Args:    strings.Fields(cfg.STTArgs),
		}, logf)
		transcriptCh, err = engine.Transcribe(ctx, nil, stt.Options{})
		if err != nil {
			return err
		}
		logf("stt: %s cmd=%s", engine.Name(), engine)
	default:
		return fmt.Errorf("unknown stt engine: %s", engineName)
	}

	backoff := time.Second
	mdnsStarted := false
	for ctx.Err() == nil {
		client, err := connectBridge(ctx, cfg.BridgeAddr)
		if err != nil {
			logf("bridge connect failed: %v", err)
		} else {
			backoff = time.Second
			client.logf("connected to bridge %s", cfg.BridgeAddr)
			if strings.TrimSpace(state.Token) == "" {
				client.logf("no token found; requesting pairing")
				if err := pair(ctx, client, cfg, state); err != nil || ctx.Err() != nil {
					client.Close()
					return err
				}
			}
			if err := hello(ctx, client, cfg, state); err != nil {
				client.Close()
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
			if cfg.MDNSEnabled && !mdnsStarted {
				if cleanup := startMDNS(cfg, state, client.logf); cleanup != nil {
					defer cleanup()
				}
				mdnsStarted = true
			}
			runSession(ctx, client, cfg, transcriptCh)
		}
		if sleepContext(ctx, backoff) != nil {
			return nil
		}
		backoff = min(2*backoff, 15*time.Second)
	}
	return nil
}

func hello(ctx context.Context, client *BridgeClient, cfg NodeConfig, state *NodeState) error {
	if err := sendHello(client, cfg, state); err != nil {
		return err
	}
	return waitForHello(ctx, client)
}

func runSession(ctx context.Context, client *BridgeClient, cfg NodeConfig, transcripts <-chan stt.Transcript) {
	ctx, cancel := context.WithCancel(ctx)
	var chat *ChatSubscriber
	if cfg.ChatSubscribe {
		engine, err := newNodeTTSEngine(cfg)
		if err != nil {
			client.logf("tts disabled: %v", err)
		} else if engine != nil && cfg.ChatSessionKey != "" {
			queue := newTTSQueue(engine, client.logf)
			defer queue.Stop()
			chat = newChatSubscriber(cfg.ChatSessionKey, queue, client.logf)
			if err := client.sendEvent("chat.subscribe", map[string]any{"sessionKey": cfg.ChatSessionKey}); err != nil {
				client.logf("chat.subscribe failed: %v", err)
			} else {
				client.logf("chat.subscribe sessionKey=%s", cfg.ChatSessionKey)
			}
		}
	}
	defer client.Close()
	defer cancel()
	if transcripts != nil {
		router, err := routing.New(cfg.RoutingPlugin, routing.Config{
			SessionKey:       cfg.SessionKey,
			AgentRequest:     cfg.AgentRequest,
			Deliver:          cfg.Deliver,
			DeliverChannel:   cfg.DeliverChannel,
			DeliverTo:        cfg.DeliverTo,
			QuickActions:     cfg.QuickActions,
			QuickPingMessage: cfg.QuickPingMessage,
		}, client, client.logf)
		if err != nil {
			client.logf("router init failed: %v", err)
		}
		go forwardTranscripts(ctx, client, cfg, transcripts, router)
	}
	if cfg.PingInterval > 0 {
		go pingLoop(ctx, client, cfg.PingInterval)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case frame, ok := <-client.frames:
			if !ok {
				client.logf("bridge error: %v", client.readErr)
				return
			}
			if err := handleFrame(client, frame, chat); err != nil {
				client.logf("frame error: %v", err)
				return
			}
		}
	}
}

func connectBridge(ctx context.Context, addr string) (*BridgeClient, error) {
	if addr == "" {
		return nil, errors.New("bridge address required")
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	client := &BridgeClient{
		conn:   conn,
		logf:   func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) },
		done:   make(chan struct{}),
		frames: make(chan map[string]any, 16),
	}
	go client.readLoop()
	go func() {
		select {
		case <-ctx.Done():
			client.Close()
		case <-client.done:
		}
	}()
	return client, nil
}

func (c *BridgeClient) Close() {
	c.closeOnce.Do(func() {
		close(c.done)
		_ = c.conn.Close()
	})
}

func (c *BridgeClient) sendFrame(frame any) error {
	payload, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.conn.Write(append(payload, 10))
	return err
}

func (c *BridgeClient) readLoop() {
	defer close(c.frames)
	c.readErr = io.EOF
	scanner := bufio.NewScanner(c.conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var frame map[string]any
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			c.logf("invalid frame: %v", err)
			continue
		}
		select {
		case c.frames <- frame:
		case <-c.done:
			return
		}
	}
	if err := scanner.Err(); err != nil {
		c.readErr = err
	}
}

func identityFrame(cfg NodeConfig, state *NodeState) map[string]any {
	return map[string]any{
		"nodeId":          state.NodeID,
		"displayName":     state.DisplayName,
		"platform":        cfg.Platform,
		"version":         cfg.Version,
		"deviceFamily":    cfg.DeviceFamily,
		"modelIdentifier": cfg.ModelIdentifier,
		"caps":            cfg.Caps,
		"commands":        cfg.Commands,
		"permissions":     permissionsOrEmpty(cfg.Permissions),
	}
}

func sendPairRequest(c *BridgeClient, cfg NodeConfig, state *NodeState) error {
	frame := identityFrame(cfg, state)
	frame["type"] = "pair-request"
	if cfg.PairSilent {
		frame["silent"] = true
	}
	return c.sendFrame(frame)
}

func sendHello(c *BridgeClient, cfg NodeConfig, state *NodeState) error {
	frame := identityFrame(cfg, state)
	frame["type"] = "hello"
	frame["token"] = state.Token
	return c.sendFrame(frame)
}

func waitForReply(ctx context.Context, c *BridgeClient, kind string, timeout time.Duration, timeoutMessage string) (map[string]any, error) {
	deadline := time.After(timeout)
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline:
			return nil, errors.New(timeoutMessage)
		case frame, ok := <-c.frames:
			if !ok {
				return nil, c.readErr
			}
			if err := handleFrame(c, frame, nil); err != nil {
				return nil, err
			}
			if frameString(frame, "type") == kind {
				return frame, nil
			}
		}
	}
}

func waitForPair(ctx context.Context, c *BridgeClient) (string, error) {
	frame, err := waitForReply(ctx, c, "pair-ok", 6*time.Minute, "pairing timeout")
	if err != nil {
		return "", err
	}
	token := frameString(frame, "token")
	if token == "" {
		return "", errors.New("pair-ok missing token")
	}
	return token, nil
}

func waitForHello(ctx context.Context, c *BridgeClient) error {
	frame, err := waitForReply(ctx, c, "hello-ok", 30*time.Second, "hello timeout")
	if err != nil {
		return err
	}
	if server := frameString(frame, "serverName"); server != "" {
		c.logf("hello ok (server=%s)", server)
	}
	if canvas := frameString(frame, "canvasHostUrl"); canvas != "" {
		c.logf("canvas host: %s", canvas)
	}
	return nil
}

func handleFrame(c *BridgeClient, frame map[string]any, chat *ChatSubscriber) error {
	switch frameString(frame, "type") {
	case "ping":
		id := frameString(frame, "id")
		if id != "" {
			_ = c.sendFrame(map[string]any{"type": "pong", "id": id})
		}
	case "error":
		code := frameString(frame, "code")
		msg := frameString(frame, "message")
		if code != "" || msg != "" {
			return fmt.Errorf("bridge error: %s %s", code, msg)
		}
	case "invoke":
		id := frameString(frame, "id")
		if id != "" {
			_ = c.sendFrame(map[string]any{
				"type": "invoke-res",
				"id":   id,
				"ok":   false,
				"error": map[string]any{
					"code":    "UNAVAILABLE",
					"message": "headless node has no commands",
				},
			})
		}
	case "req":
		id := frameString(frame, "id")
		if id != "" {
			_ = c.sendFrame(map[string]any{
				"type": "res",
				"id":   id,
				"ok":   false,
				"error": map[string]any{
					"code":    "UNAVAILABLE",
					"message": "headless node has no RPC",
				},
			})
		}
	case "event":
		evt := frameString(frame, "event")
		if evt != "" {
			payload := frameString(frame, "payloadJSON")
			c.logf("event: %s", evt)
			if evt == "chat" && chat != nil {
				chat.Handle(payload)
			}
		}
	}
	return nil
}

func forwardTranscripts(ctx context.Context, c *BridgeClient, cfg NodeConfig, in <-chan stt.Transcript, router routing.Router) {
	for {
		select {
		case <-ctx.Done():
			return
		case tr, ok := <-in:
			if !ok {
				return
			}
			text := strings.TrimSpace(tr.Text)
			// The bridge treats every transcript as a complete utterance.
			if !tr.Final || text == "" {
				continue
			}
			if router != nil {
				handled, err := router.HandleTranscript(ctx, text)
				if err != nil {
					c.logf("router error: %v", err)
				}
				if handled {
					continue
				}
			}
			if cfg.AgentRequest {
				if err := c.SendAgentRequest(cfg.SessionKey, text, cfg.Deliver, cfg.DeliverChannel, cfg.DeliverTo); err != nil {
					c.logf("agent request error: %v", err)
				}
				continue
			}
			if err := c.SendVoiceTranscript(cfg.SessionKey, text); err != nil {
				c.logf("voice transcript error: %v", err)
			}
		}
	}
}

func (c *BridgeClient) sendEvent(event string, payload map[string]any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return c.sendFrame(map[string]any{"type": "event", "event": event, "payloadJSON": string(data)})
}

func (c *BridgeClient) SendVoiceTranscript(sessionKey, text string) error {
	payload := map[string]any{"text": text}
	if sessionKey != "" {
		payload["sessionKey"] = sessionKey
	}
	return c.sendEvent("voice.transcript", payload)
}

func (c *BridgeClient) SendAgentRequest(sessionKey, text string, deliver bool, channel, to string) error {
	payload := map[string]any{"message": text}
	if sessionKey != "" {
		payload["sessionKey"] = sessionKey
	}
	if deliver && channel != "" {
		payload["deliver"] = true
		payload["channel"] = channel
		if to != "" {
			payload["to"] = to
		}
	}
	return c.sendEvent("agent.request", payload)
}

func (c *BridgeClient) SendProviderMessage(provider, to, message string) error {
	payload := map[string]any{
		"to":             to,
		"message":        message,
		"provider":       provider,
		"idempotencyKey": randomID(12),
	}
	paramsJSON, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return c.sendFrame(map[string]any{
		"type":       "req",
		"id":         randomID(8),
		"method":     "send",
		"paramsJSON": string(paramsJSON),
	})
}

func pingLoop(ctx context.Context, c *BridgeClient, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			id := randomID(8)
			_ = c.sendFrame(map[string]any{"type": "ping", "id": id})
		}
	}
}

type TTSEngine interface {
	Speak(context.Context, string) error
}

type TTSQueue struct {
	engine TTSEngine
	queue  chan string
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	logf   func(string, ...any)
}

func newTTSQueue(engine TTSEngine, logf func(string, ...any)) *TTSQueue {
	ctx, cancel := context.WithCancel(context.Background())
	q := &TTSQueue{
		engine: engine,
		queue:  make(chan string, 16),
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
		logf:   logf,
	}
	go q.loop()
	return q
}

func (q *TTSQueue) loop() {
	defer close(q.done)
	for {
		select {
		case <-q.ctx.Done():
			return
		case text := <-q.queue:
			if q.ctx.Err() != nil {
				return
			}
			if err := q.engine.Speak(q.ctx, text); err != nil {
				q.logf("tts error: %v", err)
			}
		}
	}
}

func (q *TTSQueue) Stop() {
	q.cancel()
	<-q.done
}

func (q *TTSQueue) Speak(text string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	select {
	case <-q.ctx.Done():
		return
	case q.queue <- trimmed:
	default:
		q.logf("tts queue full; dropping text")
	}
}

type systemTTSEngine struct {
	command string
	voice   string
	rate    int
	timeout time.Duration
}

func newSystemTTSEngine(cmd, voice string, rate int, timeout time.Duration) (*systemTTSEngine, error) {
	if cmd == "" {
		cmd = "espeak-ng"
	}
	resolved, err := exec.LookPath(cmd)
	if err != nil {
		return nil, err
	}
	return &systemTTSEngine{command: resolved, voice: voice, rate: rate, timeout: timeout}, nil
}

func (s *systemTTSEngine) Speak(ctx context.Context, text string) error {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	args := []string{}
	if s.voice != "" {
		args = append(args, "-v", s.voice)
	}
	if s.rate > 0 {
		args = append(args, "-s", strconv.Itoa(s.rate))
	}
	args = append(args, "--", trimmed)
	if s.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, s.command, args...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run()
}

func newNodeTTSEngine(cfg NodeConfig) (TTSEngine, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.TTSEngine)) {
	case "", "none":
		return nil, nil
	case "system":
		return newSystemTTSEngine(cfg.TTSSystemCommand, cfg.TTSSystemVoice, cfg.TTSSystemRate, cfg.TTSSystemTimeout)
	default:
		return nil, fmt.Errorf("unsupported tts engine: %s", cfg.TTSEngine)
	}
}

type ChatSubscriber struct {
	sessionKey string
	tts        *TTSQueue
	logf       func(string, ...any)
	buffers    map[string]*strings.Builder
}

func newChatSubscriber(sessionKey string, tts *TTSQueue, logf func(string, ...any)) *ChatSubscriber {
	return &ChatSubscriber{
		sessionKey: strings.TrimSpace(sessionKey),
		tts:        tts,
		logf:       logf,
		buffers:    make(map[string]*strings.Builder),
	}
}

// The session loop delivers chat events in order and owns the buffers.
func (c *ChatSubscriber) Handle(payloadJSON string) {
	if strings.TrimSpace(payloadJSON) == "" {
		return
	}
	var payload chatPayload
	if err := json.Unmarshal([]byte(payloadJSON), &payload); err != nil {
		c.logf("chat payload decode failed: %v", err)
		return
	}
	if payload.SessionKey != "" && payload.SessionKey != c.sessionKey {
		return
	}
	text := payload.text()
	switch payload.State {
	case "delta":
		if text == "" {
			return
		}
		buf := c.buffers[payload.RunID]
		if buf == nil {
			buf = &strings.Builder{}
			c.buffers[payload.RunID] = buf
		}
		if buf.Len() > 0 {
			buf.WriteByte(' ')
		}
		buf.WriteString(text)
		return
	case "final":
		if buf := c.buffers[payload.RunID]; text == "" && buf != nil {
			text = buf.String()
		}
		delete(c.buffers, payload.RunID)
	case "error":
		delete(c.buffers, payload.RunID)
		return
	}
	c.tts.Speak(text)
}

type chatPayload struct {
	RunID      string       `json:"runId"`
	SessionKey string       `json:"sessionKey"`
	State      string       `json:"state"`
	Message    *chatMessage `json:"message"`
}

type chatMessage struct {
	Role    string        `json:"role"`
	Content []chatContent `json:"content"`
}

type chatContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (p *chatPayload) text() string {
	if p.Message == nil {
		return ""
	}
	var b strings.Builder
	for _, part := range p.Message.Content {
		text := strings.TrimSpace(part.Text)
		if text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		b.WriteString(text)
	}
	return b.String()
}

func startMDNS(cfg NodeConfig, state *NodeState, logf func(string, ...any)) func() {
	service := strings.TrimSpace(cfg.MDNSService)
	if service == "" {
		service = "_clawdbot-node._tcp"
	}
	domain := strings.TrimSpace(cfg.MDNSDomain)
	if domain == "" {
		domain = "local."
	}
	name := strings.TrimSpace(cfg.MDNSName)
	if name == "" {
		name = strings.TrimSpace(state.DisplayName)
	}
	if name == "" {
		name = defaultDisplayName()
	}
	if !strings.Contains(strings.ToLower(name), "clawdbot") {
		name = fmt.Sprintf("%s (Clawdbot)", name)
	}
	displayName := prettifyInstanceName(name)
	hostLabel, _, _ := strings.Cut(strings.TrimSpace(defaultDisplayName()), ".")
	hostLabel = cmp.Or(hostLabel, "clawgo")
	bridgeHost, bridgePort := parseBridgeAddr(cfg.BridgeAddr)
	txt := []string{"role=node", fmt.Sprintf("displayName=%s", displayName), fmt.Sprintf("lanHost=%s.local", hostLabel), fmt.Sprintf("nodeId=%s", state.NodeID), "transport=node"}
	if bridgeHost != "" {
		txt = append(txt, fmt.Sprintf("bridgeHost=%s", bridgeHost))
	}
	if bridgePort > 0 {
		txt = append(txt, fmt.Sprintf("bridgePort=%d", bridgePort))
	}
	if cfg.Platform != "" {
		txt = append(txt, fmt.Sprintf("platform=%s", cfg.Platform))
	}
	if cfg.Version != "" {
		txt = append(txt, fmt.Sprintf("version=%s", cfg.Version))
	}
	if cfg.DeviceFamily != "" {
		txt = append(txt, fmt.Sprintf("deviceFamily=%s", cfg.DeviceFamily))
	}
	if cfg.ModelIdentifier != "" {
		txt = append(txt, fmt.Sprintf("modelIdentifier=%s", cfg.ModelIdentifier))
	}

	listener, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		logf("mdns listen failed: %v", err)
		return nil
	}
	port := listener.Addr().(*net.TCPAddr).Port
	server, err := zeroconf.Register(name, service, domain, port, txt, nil)
	if err != nil {
		_ = listener.Close()
		logf("mdns register failed: %v", err)
		return nil
	}
	logf("mdns: advertised %s on %s (%s) port=%d", name, service, domain, port)
	return func() {
		server.Shutdown()
		_ = listener.Close()
	}
}

func parseBridgeAddr(addr string) (string, int) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", 0
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, 0
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return host, 0
	}
	return host, port
}

func defaultStatePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "./clawgo.json"
	}
	return filepath.Join(home, ".clawdbot", "clawgo.json")
}

func loadOrInitState(cfg NodeConfig) (*NodeState, error) {
	var st NodeState
	data, err := os.ReadFile(cfg.StatePath)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return nil, err
	}
	if !missing {
		if err := json.Unmarshal(data, &st); err != nil {
			return nil, err
		}
	}
	if st.NodeID == "" {
		st.NodeID = deriveNodeID()
	}
	if st.DisplayName == "" {
		st.DisplayName = defaultDisplayName()
	}
	if missing {
		if err := saveState(cfg.StatePath, &st); err != nil {
			return nil, err
		}
	}
	st.NodeID = cmp.Or(cfg.NodeID, st.NodeID)
	st.DisplayName = cmp.Or(cfg.DisplayName, st.DisplayName)
	return &st, nil
}

func saveState(path string, st *NodeState) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, payload, 0o600)
}

func deriveNodeID() string {
	host := defaultDisplayName()
	base := sanitizeID(host)
	if mid := machineID(); mid != "" {
		return fmt.Sprintf("%s-%s", base, mid[:8])
	}
	return fmt.Sprintf("%s-%s", base, randomID(6))
}

func defaultDisplayName() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return "clawgo"
	}
	return host
}

func machineID() string {
	data, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(data))
	id = strings.ReplaceAll(id, "-", "")
	if len(id) < 8 {
		return ""
	}
	return id
}

func sanitizeID(input string) string {
	id := strings.Map(func(r rune) rune {
		if ('a' <= r && r <= 'z') || ('0' <= r && r <= '9') {
			return r
		}
		return '-'
	}, strings.ToLower(input))
	return cmp.Or(strings.Trim(id, "-"), "node")
}

func randomID(n int) string {
	buf := make([]byte, n)
	rand.Read(buf)
	return hex.EncodeToString(buf)
}

func splitCSV(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

func permissionsOrEmpty(perms map[string]bool) map[string]bool {
	if perms == nil {
		return map[string]bool{}
	}
	return perms
}

func permissionsFromString(value string) map[string]bool {
	items := splitCSV(value)
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[item] = true
	}
	return out
}

func prettifyInstanceName(name string) string {
	normalized := strings.TrimSpace(strings.Join(strings.Fields(name), " "))
	if normalized == "" {
		return name
	}
	lower := strings.ToLower(normalized)
	suffix := " (clawdbot)"
	if strings.HasSuffix(lower, suffix) {
		normalized = strings.TrimSpace(normalized[:len(normalized)-len(suffix)])
	}
	return normalized
}

func frameString(frame map[string]any, key string) string {
	value := frame[key]
	if value == nil {
		return ""
	}
	if s, ok := value.(string); ok {
		return s
	}
	return fmt.Sprint(value)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	os.Exit(1)
}

func detectDeviceFamily() string {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	if strings.Contains(strings.ToLower(string(data)), "raspberry pi") {
		return "raspi"
	}
	return ""
}
