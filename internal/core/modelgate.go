// Copyright (C) 2026 MysteryGodzilla
// Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
// SPDX-License-Identifier: GPL-3.0-only

package core

import "context"

// WithHeldGate runs fn under the gate slot its caller already holds and doesn't use while it waits: a
// delegate working for a task. Asking for a second slot could never succeed with only one.
func WithHeldGate(key, operation, source string, fn func()) {
	id := trackInflight(key, operation, source)
	defer untrackInflight(id)
	markRunning(id)
	fn()
}

// WithModelGate runs fn holding the process-wide model gate, so model work outside any conversation
// (self-note proposals) waits its turn behind replies instead of competing with them. False if ctx
// ended before the gate was free.
func WithModelGate(ctx context.Context, fn func()) bool {
	if !globalGate.LockWithContext(ctx) {
		return false
	}
	defer globalGate.Unlock()
	fn()
	return true
}
