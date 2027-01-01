// Copyright (C) 2026 MysteryGodzilla
// Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
// SPDX-License-Identifier: GPL-3.0-only

package llm

import (
	"context"
	"log/slog"
	"regexp"
	"strconv"
	"strings"

	"github.com/alexschlessinger/pollytool/llm"
	"github.com/alexschlessinger/pollytool/messages"
)

const (
	// fitTries is how often one model call is shortened and sent again.
	fitTries = 3
	// fitBytesPerToken is high on purpose: freeing too little costs another round.
	fitBytesPerToken = 4
	// fitMargin leaves room, in tokens, for the next tool result or a longer count than reported.
	fitMargin = 256
	// fitResultKeep is what is left of a tool result from an earlier turn.
	fitResultKeep = 300
	// fitResultMin is the least a tool result of the current turn is cut to.
	fitResultMin = 1200

	fitCutNote = "\n[the rest was left out: the conversation is too long]"
)

// fitContext sends a request the backend refused as longer than the model's context again, shortened.
// History is folded between turns, so within one a couple of web searches can outgrow the context;
// the request then failed, and the channel got the backend error. Only what is sent is shortened.
type fitContext struct{ llm.LLM }

func (f fitContext) ChatCompletionStream(ctx context.Context, req *llm.CompletionRequest, p llm.EventStreamProcessor) <-chan *messages.StreamEvent {
	out := make(chan *messages.StreamEvent, 10)
	go func() {
		defer close(out)
		attempt := *req
		for try := 1; ; try++ {
			sent, again := false, false
			for ev := range f.LLM.ChatCompletionStream(ctx, &attempt, p) {
				if ev.Type == messages.EventTypeError && !sent && try <= fitTries && ctx.Err() == nil {
					if over, ok := overContext(ev.Error); ok {
						shorter, freed := shorten(attempt.Messages, (over+req.MaxTokens+fitMargin)*fitBytesPerToken)
						if freed > 0 {
							slog.Warn("context_overflow_shortened", "over_tokens", over, "freed_bytes", freed,
								"messages", len(attempt.Messages), "kept", len(shorter))
							attempt.Messages, again = shorter, true
							continue
						}
					}
				}
				if again {
					continue
				}
				sent = true
				select {
				case out <- ev:
				case <-ctx.Done():
				}
			}
			if !again {
				return
			}
		}
	}()
	return out
}

// overCounts finds the prompt and context sizes in llama.cpp's message ("request (17427 tokens)
// exceeds the available context size (16384 tokens)").
var overCounts = regexp.MustCompile(`request \((\d+) tokens\) exceeds the available context size \((\d+) tokens\)`)

// overContext reports whether err says the prompt is longer than the model's context, and by how many
// tokens (0 when it doesn't say).
func overContext(err error) (int, bool) {
	if err == nil {
		return 0, false
	}
	text := err.Error()
	if m := overCounts.FindStringSubmatch(text); m != nil {
		prompt, _ := strconv.Atoi(m[1])
		size, _ := strconv.Atoi(m[2])
		return max(prompt-size, 0), true
	}
	for _, s := range []string{"exceed_context_size", "context_length_exceeded", "maximum context length"} {
		if strings.Contains(text, s) {
			return 0, true
		}
	}
	return 0, false
}

// shorten returns msgs with at least need bytes less where it can, and how many it freed: tool results
// of earlier turns first, then the oldest turns, then this turn's tool results, oldest first. The
// system prompt and the turn being answered always stay.
func shorten(msgs []messages.ChatMessage, need int) ([]messages.ChatMessage, int) {
	out := append([]messages.ChatMessage(nil), msgs...)
	freed := 0
	now := len(out)
	for i, m := range out {
		if m.Role == messages.MessageRoleUser {
			now = i
		}
	}
	if now == len(out) {
		now = 0
	}
	cut := func(from, to, keep int) {
		for i := from; i < to && freed < need; i++ {
			if out[i].Role != messages.MessageRoleTool {
				continue
			}
			size := max(keep, len(out[i].Content)-(need-freed)-len(fitCutNote))
			if len(out[i].Content) <= size+len(fitCutNote) {
				continue
			}
			was := len(out[i].Content)
			out[i].Content = strings.ToValidUTF8(out[i].Content[:size], "") + fitCutNote
			freed += was - len(out[i].Content)
		}
	}
	cut(0, now, fitResultKeep)

	system, convo := splitSystem(out)
	now -= len(system)
	drop := 0
	for drop < now && freed < need {
		next := nextTurnStart(convo, drop+1)
		for _, m := range convo[drop:next] {
			freed += messageBytes(m)
		}
		drop = next
	}
	out = append(append([]messages.ChatMessage(nil), system...), convo[drop:]...)

	cut(0, len(out), fitResultMin)
	return out, freed
}

// messageBytes is the text a message sends.
func messageBytes(m messages.ChatMessage) int {
	n := len(m.Content)
	for _, p := range m.Parts {
		n += len(p.Text)
	}
	for _, tc := range m.ToolCalls {
		n += len(tc.Name) + len(tc.Arguments)
	}
	return n
}
