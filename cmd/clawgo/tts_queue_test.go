package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSessionStopsSpeechOnDisconnect(t *testing.T) {
	client, peer, _ := readLoopFixture(t)
	if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	script, marker := speechRecorder(t)
	cfg := NodeConfig{ChatSubscribe: true, ChatSessionKey: "main", TTSEngine: "system", TTSSystemCommand: script}
	done := make(chan struct{})
	go func() {
		defer close(done)
		runSession(t.Context(), client, cfg, nil)
	}()
	var sub map[string]any
	if err := json.NewDecoder(peer).Decode(&sub); err != nil || sub["event"] != "chat.subscribe" {
		t.Fatalf("subscription = %v, error = %v", sub, err)
	}
	for _, payload := range []string{
		`{"sessionKey":"other","state":"delta","message":{"content":[{"text":"ignore"}]}}`,
		`{"state":"delta","message":{"content":[{"text":"one"}]}}`,
		`{"state":"delta","message":{"content":[{"text":"two"}]}}`,
		`{"state":"final"}`,
	} {
		if err := json.NewEncoder(peer).Encode(map[string]string{"type": "event", "event": "chat", "payloadJSON": payload}); err != nil {
			t.Fatal(err)
		}
	}
	waitForSpeech(t, marker, "one two")
	peer.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("session did not stop on bridge disconnect")
	}
	raw, err := os.ReadFile(marker + ".pid")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	child, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Release()
	if err := child.Signal(syscall.Signal(0)); !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("speech still running after disconnect: %v", err)
	}
}

func TestTTSQueueStopCancelsActiveSpeech(t *testing.T) {
	script, started := speechRecorder(t)
	engine, err := newSystemTTSEngine(script, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	q := newTTSQueue(engine, func(string, ...any) {})
	t.Cleanup(q.Stop)
	q.Speak("first")
	waitForSpeech(t, started, "first")
	q.Speak("queued")
	done := make(chan struct{})
	go func() { q.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not reap active speech")
	}
	q.Stop()
	q.Speak("after stop")
	raw, err := os.ReadFile(started)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(raw)) != "first" {
		t.Fatalf("unexpected marker %q", raw)
	}
	select {
	case <-q.done:
	default:
		t.Fatal("queue worker still running")
	}
}

func speechRecorder(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "speak")
	marker := filepath.Join(dir, "spoken")
	t.Setenv("SPEECH_MARKER", marker)
	if err := os.WriteFile(script, []byte(`#!/bin/sh
echo $$ > "$SPEECH_MARKER.pid"
echo "$2" >> "$SPEECH_MARKER"
exec sleep 60
`), 0o700); err != nil {
		t.Fatal(err)
	}
	return script, marker
}

func waitForSpeech(t *testing.T, marker, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(marker)
		if err == nil && strings.TrimSpace(string(data)) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("speech marker = %q, %v, want %q", data, err, want)
		}
		time.Sleep(time.Millisecond)
	}
}
