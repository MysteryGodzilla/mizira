// Copyright (C) 2026 MysteryGodzilla
// Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
// SPDX-License-Identifier: GPL-3.0-only

package bot

import (
	"context"
	"net"
	"os"
	"testing"

	"B4reMetal/metald/internal/config"
	"B4reMetal/metald/internal/core"
	mocktest "B4reMetal/metald/internal/testing"
)

// TestMain keeps every store the tests open in a throwaway directory.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "metald-test-")
	if err != nil {
		panic(err)
	}
	core.SetDataDir(dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// Started console-only on a taken port, the bot used to stay up with neither a console nor IRC.
func TestStartAdminKnowsWhenItsPortIsTaken(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := mocktest.DefaultTestConfig()
	cfg.Bot.AdminListen, cfg.Bot.AdminToken = taken.Addr().String(), "s3cret"
	start := func() bool {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		return startAdmin(ctx, cfg, []*config.ServerConfig{cfg.Server}, mocktest.NewMockSystem(), newCommandRegistry())
	}
	if start() {
		t.Error("the console is said to be up on a port something else holds")
	}
	taken.Close()
	if !start() {
		t.Error("the console didn't start on a free port")
	}
}
