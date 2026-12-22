package main

import (
	"errors"
	"flag"
	"strings"
	"testing"
)

func TestBlankStatePathUsesDefaultForPairAndRun(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, cmd := range []string{"pair", "run"} {
		cfg, err := parseFlags(cmd, []string{"-state", "  "})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.StatePath != defaultStatePath() {
			t.Errorf("%s state path = %q, want %q", cmd, cfg.StatePath, defaultStatePath())
		}
	}
}

func TestChatSessionDefaultsToOutgoingSession(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "default", want: "main"},
		{name: "outgoing", args: []string{"-session-key", "other"}, want: "other"},
		{name: "explicit", args: []string{"-session-key", "other", "-chat-session-key", "main"}, want: "main"},
		{name: "trimmed", args: []string{"-session-key", " other "}, want: "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := parseFlags("run", tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ChatSessionKey != tc.want {
				t.Fatalf("chat session=%q, want %q", cfg.ChatSessionKey, tc.want)
			}
		})
	}
}

func TestScopeFlags(t *testing.T) {
	for _, cmd := range []string{"pair", "run"} {
		if _, err := parseFlags(cmd, []string{"--help"}); !errors.Is(err, flag.ErrHelp) {
			t.Errorf("%s --help: %v", cmd, err)
		}
		for _, name := range strings.Fields("bridge node-id display-name platform version device-family model-identifier caps commands permissions session-key chat-session-key deliver-channel deliver-to stdin-file router tts-system-command tts-system-voice stt-command stt-engine tts-engine mdns-domain mdns-service mdns-name") {
			for _, args := range [][]string{{"-" + name, ""}, {"--" + name + "=  "}, {"-" + name}, {"-" + name, "--stdin"}, {"-" + name, "--typo=bad"}, {"-" + name, "", "-" + name, "ok"}} {
				if _, err := parseFlags(cmd, args); err == nil || !strings.Contains(err.Error(), name) {
					t.Errorf("%s %q: want error naming flag, got %v", cmd, args, err)
				}
			}
		}
	}
}

func TestScopeAfterTypedFlags(t *testing.T) {
	for _, prefix := range [][]string{{"-ping-interval", "5s"}, {"-tts-system-timeout", "1m"}, {"-tts-system-rate", "120"}, {"-stdin"}, {"-mdns=false"}} {
		for _, target := range [][]string{{"-session-key", ""}, {"-stdin-file", "--stdin"}} {
			args := append(prefix, target...)
			if _, err := parseFlags("run", args); err == nil || !strings.Contains(err.Error(), target[0]) {
				t.Errorf("%q: want target error, got %v", args, err)
			}
		}
	}
}

func TestFreeTextCannotSwallowTargets(t *testing.T) {
	for _, option := range []string{"-ping-message", "-stt-args"} {
		if _, err := parseFlags("run", []string{option, "--session-key="}); err == nil {
			t.Errorf("%s consumed --session-key", option)
		}
	}
}

func TestLiteralFlagLikeTargets(t *testing.T) {
	cfg, err := parseFlags("run", []string{"--stdin-file=--stdin", "-stt-args", "--model test"})
	if err != nil || cfg.StdinPath != "--stdin" {
		t.Fatalf("flag-like filename: %q, %v", cfg.StdinPath, err)
	}
}

func TestDeliveryRequiresBothTargets(t *testing.T) {
	for _, args := range [][]string{{"-deliver"}, {"-deliver", "-deliver-channel", "telegram"}, {"-deliver", "-deliver-to", "fixture"}} {
		if _, err := parseFlags("run", args); err == nil {
			t.Errorf("%q: missing delivery target accepted", args)
		}
	}
	if _, err := parseFlags("run", []string{"-deliver", "-deliver-channel", "telegram", "-deliver-to", "-123"}); err != nil {
		t.Fatal(err)
	}
}
