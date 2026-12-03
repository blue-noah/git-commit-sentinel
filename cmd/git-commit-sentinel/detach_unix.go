//go:build !windows

package main

import "syscall"

// detachedProcAttr puts the flush in its own session, so it outlives the
// hook's process group (ADR 0005).
func detachedProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setsid: true} }
