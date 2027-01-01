// Copyright (C) 2026 MysteryGodzilla
// Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
// SPDX-License-Identifier: GPL-3.0-only

//go:build !windows

package keeper

import (
	"os"
	"os/exec"
	"syscall"
)

func prepare(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// family is a started child and everything it starts, as a process group.
type family struct{ pgid int }

func adopt(p *os.Process) (*family, error) { return &family{p.Pid}, nil }

func (f *family) kill() error { return syscall.Kill(-f.pgid, syscall.SIGKILL) }

func (f *family) release() {}
