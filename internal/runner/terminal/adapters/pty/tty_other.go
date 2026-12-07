//go:build unix && !linux

package pty

import "syscall"

// awaitExit is not available off Linux (false): Wait reaps the shell first, and signals reach its process group
// only.
func awaitExit(int) bool { return false }

func signalSession(int, syscall.Signal) {}
