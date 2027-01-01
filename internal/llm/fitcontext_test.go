// Copyright (C) 2026 MysteryGodzilla
// Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
// SPDX-License-Identifier: GPL-3.0-only

package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/alexschlessinger/pollytool/llm"
	"github.com/alexschlessinger/pollytool/messages"
)

// smallLLM refuses a prompt over size bytes the way llama.cpp does, and answers any other.
type smallLLM struct {
	size int
	err  error // what it answers instead of the size refusal
	seen [][]messages.ChatMessage
}

func (s *smallLLM) ChatCompletionStream(_ context.Context, req *llm.CompletionRequest, _ llm.EventStreamProcessor) <-chan *messages.StreamEvent {
	s.seen = append(s.seen, req.Messages)
	n := 0
	for _, m := range req.Messages {
		n += messageBytes(m)
	}
	ch := make(chan *messages.StreamEvent, 2)
	defer close(ch)
	if n > s.size {
		err := s.err
		if err == nil {
			err = fmt.Errorf(`error during chat completions streaming: 400 Bad Request {"code":400,"message":"request (%d tokens) exceeds `+
				`the available context size (%d tokens), try increasing it","type":"exceed_context_size_error"}`, n/4, s.size/4)
		}
		ch <- &messages.StreamEvent{Type: messages.EventTypeError, Error: err}
		return ch
	}
	ch <- &messages.StreamEvent{Type: messages.EventTypeContent, Content: "hi"}
	ch <- &messages.StreamEvent{Type: messages.EventTypeComplete, Message: &messages.ChatMessage{Role: messages.MessageRoleAssistant, Content: "hi"}}
	return ch
}

func talk(role, text string) messages.ChatMessage {
	return messages.ChatMessage{Role: role, Content: text}
}

// twoSearches is a turn late in a long conversation, with two web searches in it.
func twoSearches() []messages.ChatMessage {
	long := func(s string, n int) string { return s + strings.Repeat(" word", n/5) }
	return []messages.ChatMessage{
		talk(messages.MessageRoleSystem, long("rules", 4000)),
		talk(messages.MessageRoleUser, "(nick:bob) "+long("first", 2000)),
		talk(messages.MessageRoleAssistant, "looking"),
		talk(messages.MessageRoleTool, long("old result", 6000)),
		talk(messages.MessageRoleAssistant, "found it"),
		talk(messages.MessageRoleUser, "(nick:bob) "+long("second", 2000)),
		talk(messages.MessageRoleAssistant, "ok"),
		talk(messages.MessageRoleUser, "(nick:alice) check that yourself"),
		talk(messages.MessageRoleAssistant, "searching"),
		talk(messages.MessageRoleTool, long("search one", 6600)),
		talk(messages.MessageRoleAssistant, "once more"),
		talk(messages.MessageRoleTool, long("search two", 5600)),
	}
}

func events(ch <-chan *messages.StreamEvent) (text string, err error) {
	for ev := range ch {
		switch ev.Type {
		case messages.EventTypeContent:
			text += ev.Content
		case messages.EventTypeError:
			err = ev.Error
		}
	}
	return text, err
}

// Two web searches in one turn outgrew the context, and she answered "something went wrong".
func TestAnOverlongPromptIsShortenedAndSentAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		size     int
		keeps    []string // text that has to reach the model in the end
		loses    []string
		requests int
	}{
		"fits":                      {40000, []string{"old result", "first", "search one"}, nil, 1},
		"an old result is enough":   {23000, []string{"first", "second", "search one", "search two"}, nil, 2},
		"the oldest turns go next":  {17500, []string{"check that yourself", "search one", "search two"}, []string{"first"}, 2},
		"then this turn's searches": {9000, []string{"rules", "check that yourself", "search one", "search two"}, []string{"first", "second"}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			small := &smallLLM{size: tc.size}
			req := &llm.CompletionRequest{Messages: twoSearches(), MaxTokens: 100}
			text, err := events(fitContext{small}.ChatCompletionStream(context.Background(), req, nil))
			if err != nil || text != "hi" {
				t.Fatalf("got %q, %v", text, err)
			}
			if len(small.seen) != tc.requests {
				t.Errorf("asked %d times, want %d", len(small.seen), tc.requests)
			}
			var sent strings.Builder
			for _, m := range small.seen[len(small.seen)-1] {
				sent.WriteString(m.Content + "\n")
			}
			for _, want := range tc.keeps {
				if !strings.Contains(sent.String(), want) {
					t.Errorf("%q didn't reach the model", want)
				}
			}
			for _, gone := range tc.loses {
				if strings.Contains(sent.String(), gone) {
					t.Errorf("%q was still sent", gone)
				}
			}
			if got := twoSearches(); req.Messages[3].Content != got[3].Content || len(req.Messages) != len(got) {
				t.Error("the caller's messages were changed")
			}
		})
	}
}

// A tool result never goes out without the call it answers, so turns are dropped whole.
func TestShortenDropsWholeTurns(t *testing.T) {
	out, _ := shorten(twoSearches(), 12000)
	if out[0].Role != messages.MessageRoleSystem || out[1].Role != messages.MessageRoleUser {
		t.Errorf("after the system prompt comes %q, want a user turn", out[1].Role)
	}
}

func TestOnlyAnOverlongPromptIsRetried(t *testing.T) {
	small := &smallLLM{size: 100, err: errors.New("503 Service Unavailable")}
	req := &llm.CompletionRequest{Messages: twoSearches()}
	if _, err := events(fitContext{small}.ChatCompletionStream(context.Background(), req, nil)); err == nil || len(small.seen) != 1 {
		t.Errorf("asked %d times, error %v; want one try and its error", len(small.seen), err)
	}
	// Nothing left to shorten: the error is passed on rather than asked for ever.
	small = &smallLLM{size: 10}
	if _, err := events(fitContext{small}.ChatCompletionStream(context.Background(), req, nil)); err == nil || len(small.seen) > fitTries+1 {
		t.Errorf("asked %d times, error %v", len(small.seen), err)
	}
	for _, text := range []string{"context_length_exceeded", "This model's maximum context length is 8192 tokens"} {
		if _, ok := overContext(errors.New(text)); !ok {
			t.Errorf("%q not recognised", text)
		}
	}
}
