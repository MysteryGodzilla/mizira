// Copyright (C) 2026 MysteryGodzilla
// Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
// SPDX-License-Identifier: GPL-3.0-only

package keeper

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// createNoWindow gives the child a console of its own that is never shown, so neither it nor the
// tools it runs open a window.
const createNoWindow = 0x08000000

func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
}

// family is a started child and everything it starts, as a job object.
type family struct{ job windows.Handle }

func adopt(p *os.Process) (*family, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, h)
		_ = windows.CloseHandle(h)
	}
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	return &family{job}, nil
}

func (f *family) kill() error { return windows.TerminateJobObject(f.job, 1) }

func (f *family) release() { _ = windows.CloseHandle(f.job) }
