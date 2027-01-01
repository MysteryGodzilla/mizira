// Copyright (C) 2026 MysteryGodzilla
// Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/alexschlessinger/pollytool/messages"
	"github.com/alexschlessinger/pollytool/sessions"
)

func savedStore(t *testing.T) (*PersistentSessionStore, *ContextDB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "context.db")
	db, err := OpenContextDB(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewPersistentSessionStore(db, &sessions.Metadata{}), db, path
}

// onDisk is what a restart would restore for key.
func onDisk(t *testing.T, path, key string) []string {
	t.Helper()
	db, err := OpenContextDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var out []string
	for _, m := range NewPersistentSessionStore(db, &sessions.Metadata{}).load(key) {
		out = append(out, m.Content)
	}
	return out
}

// Two requests right after a restart: the second got the session before its history was in it.
func TestARacingFirstRequestWaitsForTheHistory(t *testing.T) {
	store, db, _ := savedStore(t)
	saved, _ := store.Get("net/#test")
	saved.AddMessage(messages.ChatMessage{Role: messages.MessageRoleUser, Content: "(nick:alice) hi"})
	store.Flush()

	restarted := NewPersistentSessionStore(db, &sessions.Metadata{})
	db.mu.Lock() // the first restore waits here
	got := make(chan int, 2)
	for range 2 {
		go func() {
			sess, _ := restarted.Get("net/#test")
			got <- len(sess.GetHistory())
		}()
	}
	select {
	case n := <-got:
		t.Errorf("a request went on with %d messages while the history was loading", n)
		got <- n
	case <-time.After(50 * time.Millisecond):
	}
	db.mu.Unlock()
	for range 2 {
		if n := <-got; n != 1 {
			t.Errorf("history has %d messages, want 1", n)
		}
	}
}

func TestAFailedSaveIsTriedAgain(t *testing.T) {
	store, db, path := savedStore(t)
	s, _ := store.Get("net/#chat")
	s.AddMessage(messages.ChatMessage{Role: messages.MessageRoleUser, Content: "(nick:alice) keep this"})

	if _, err := db.db.Exec(`ALTER TABLE sessions RENAME TO away`); err != nil {
		t.Fatal(err)
	}
	store.Flush()
	if _, err := db.db.Exec(`ALTER TABLE away RENAME TO sessions`); err != nil {
		t.Fatal(err)
	}
	if got := onDisk(t, path, "net/#chat"); len(got) != 0 {
		t.Fatalf("saved %q while the table was gone", got)
	}
	store.Flush()
	if got := onDisk(t, path, "net/#chat"); len(got) != 1 {
		t.Errorf("on disk after the next flush: %q, want the message", got)
	}
}

// Requests outlive the cancellation that ends them by a moment, and may write their exchange in it.
func TestTheLastSaveWaitsForRunningRequests(t *testing.T) {
	store, _, path := savedStore(t)
	s, _ := store.Get("net/#late")
	started, finish := make(chan struct{}), make(chan struct{})
	go WithRequestLock(context.Background(), "net/#late", "addressed", func() {
		close(started)
		<-finish
		s.AddMessage(messages.ChatMessage{Role: messages.MessageRoleUser, Content: "(nick:alice) last words"})
	}, nil)
	<-started

	stop := store.KeepSaving(10 * time.Second)
	stopped := make(chan struct{})
	go func() { stop(); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("stopped saving with a request still running")
	case <-time.After(200 * time.Millisecond):
	}
	close(finish)
	<-stopped
	if got := onDisk(t, path, "net/#late"); len(got) != 1 {
		t.Errorf("on disk after shutdown: %q, want the last exchange", got)
	}
}

// A request that never ends can't hold the shutdown up for ever.
func TestShutdownGivesUpOnAStuckRequest(t *testing.T) {
	store, _, _ := savedStore(t)
	started, finish := make(chan struct{}), make(chan struct{})
	go WithRequestLock(context.Background(), "net/#stuck", "addressed", func() { close(started); <-finish }, nil)
	<-started
	defer close(finish)
	start := time.Now()
	store.KeepSaving(100 * time.Millisecond)()
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("shutdown took %s", took)
	}
}
