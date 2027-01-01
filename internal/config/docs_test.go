// Copyright (C) 2026 MysteryGodzilla
// Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
// SPDX-License-Identifier: GPL-3.0-only

package config

import (
	"os"
	"strings"
	"testing"
)

// The bot refuses to start without every one of these, so the docs list them all.
func TestDocsListEveryRequiredPrompt(t *testing.T) {
	for _, doc := range []string{"README.md", "AGENTS.md"} {
		b, err := os.ReadFile("../../" + doc)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range PromptKeys {
			if !strings.Contains(string(b), "`"+key+"`") {
				t.Errorf("%s doesn't name `%s`", doc, key)
			}
		}
	}
}
