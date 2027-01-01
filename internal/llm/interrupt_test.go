// Copyright (C) 2026 MysteryGodzilla
// Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
// SPDX-License-Identifier: GPL-3.0-only

package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lrstanley/girc"

	"B4reMetal/metald/internal/core"
	mocktest "B4reMetal/metald/internal/testing"
)

// roundLLM answers a round by calling during, or hangs until the round is cancelled.
type roundLLM struct {
	started chan struct{}
	during  func()
}

func (l *roundLLM) ChatCompletionStream(ctx core.ChatContextInterface, _ *CompletionRequest) <-chan string {
	out := make(chan string, 1)
	go func() {
		defer close(out)
		close(l.started)
		if l.during == nil {
			<-ctx.Done()
			return
		}
		l.during()
		out <- "done, I think"
	}()
	return out
}

func workStore(t *testing.T, spec core.TaskSpec) (*core.TaskStore, core.Task) {
	t.Helper()
	db, err := core.Context()
	if err != nil {
		t.Fatal(err)
	}
	store, err := core.NewTaskStore(db)
	if err != nil {
		t.Fatal(err)
	}
	net := "net-" + strings.ToLower(strings.ReplaceAll(t.Name(), "/", "-"))
	if _, err := store.Start(net, "#test", "bob", "bob!u@h", spec, true, core.TaskLimits{}); err != nil {
		t.Fatal(err)
	}
	task, ok := store.Claim(net)
	if !ok {
		t.Fatal("nothing to claim")
	}
	return store, task
}

// +stop and a shutdown leave the work queued. It used to be marked failed, and +stop never reached it.
func TestInterruptedWorkGoesBackInTheQueue(t *testing.T) {
	for name, interrupt := range map[string]func(shutdown func()){
		"stop":     func(func()) { core.Requests().CancelAll("") },
		"shutdown": func(shutdown func()) { shutdown() },
	} {
		for _, kind := range []string{core.KindTask, core.KindGoal, core.KindSchedule} {
			t.Run(name+" "+kind, func(t *testing.T) {
				store, task := workStore(t, core.TaskSpec{Kind: kind, Objective: "count to ten", MaxRuns: 5})
				llm := &roundLLM{started: make(chan struct{})}
				sys := mocktest.NewMockSystem()
				sys.LLM = llm
				parent, shutdown := context.WithCancel(context.Background())
				defer shutdown()
				ended := make(chan struct{})
				go func() {
					defer close(ended)
					runRound(parent, mocktest.DefaultTestConfig(), sys, girc.New(girc.Config{Server: "127.0.0.1", Port: 1, Nick: "botty", User: "botty"}), nil, store, task)
				}()
				<-llm.started
				interrupt(shutdown)
				select {
				case <-ended:
				case <-time.After(5 * time.Second):
					t.Fatal("the round is still running")
				}
				if got, _ := store.Get(task.Network, task.ID); got.Status != core.TaskQueued || got.Runs != 0 {
					t.Errorf("after the interruption: %s, %d runs; want it queued with none used", got.Status, got.Runs)
				}
			})
		}
	}
}

func TestNothingIsDueWhileStopped(t *testing.T) {
	store, task := workStore(t, core.TaskSpec{Objective: "count to ten"})
	store.Release(task.ID)
	defer core.SetState(core.SetState(core.Stopped))
	if _, ok := store.Claim(task.Network); ok {
		t.Error("work started while stopped")
	}
	core.SetState(core.Running)
	if got, ok := store.Claim(task.Network); !ok || got.ID != task.ID {
		t.Error("the work didn't start again after resuming")
	}
}

// The reviewer read the checklist and notes as they were before the round that filled them in, and ran
// beside other model work.
func TestTheReviewerSeesThisRoundsNotesAndWaitsItsTurn(t *testing.T) {
	store, task := workStore(t, core.TaskSpec{Kind: core.KindGoal, Objective: "gcd in C", MaxRuns: 5})
	var asked atomic.Int32
	seen := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		var body struct{ Messages []struct{ Content string } }
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen <- body.Messages[1].Content
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"CONTINUE: more"}}]}`))
	}))
	defer srv.Close()
	cfg := mocktest.DefaultTestConfig()
	cfg.API.OpenAIURL = srv.URL
	old := core.Concurrency()
	core.SetConcurrency(1)
	defer core.SetConcurrency(old)

	release, waiting := make(chan struct{}), make(chan struct{})
	llm := &roundLLM{started: make(chan struct{}), during: func() {
		_ = store.SetTodo(task.ID, []core.TodoItem{{Text: "test zero inputs", Done: true}})
		_ = store.AddNote(task.ID, "gcc is there")
		// Next in line for the slot this round holds, so the review comes after it.
		go core.WithModelGate(context.Background(), func() { close(waiting); <-release })
		time.Sleep(100 * time.Millisecond)
	}}
	sys := mocktest.NewMockSystem()
	sys.LLM = llm
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		runRound(context.Background(), cfg, sys, girc.New(girc.Config{Server: "127.0.0.1", Port: 1, Nick: "botty", User: "botty"}), nil, store, task)
	}()
	<-waiting
	time.Sleep(200 * time.Millisecond)
	if asked.Load() != 0 {
		t.Error("the review ran while the model was busy")
	}
	close(release)
	got := <-seen
	for _, want := range []string{"[x] test zero inputs", "gcc is there"} {
		if !strings.Contains(got, want) {
			t.Errorf("the reviewer didn't see %q: %q", want, got)
		}
	}
	<-ended
}
