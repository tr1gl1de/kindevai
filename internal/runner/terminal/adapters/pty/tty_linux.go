package pty

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// awaitExit blocks until the process exited, leaving it unreaped (a zombie keeps its pid); true: supported.
func awaitExit(pid int) bool {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if !errors.Is(err, syscall.EINTR) {
			return true
		}
	}
}

// signalSession sends sig to every process of session sid (the shell's pid: it is the session leader). Processes
// that started a session of their own (setsid, daemons) are out of reach by design.
func signalSession(sid int, sig syscall.Signal) {
	self := os.Getpid()
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self || pid == sid {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		if s, ok := sessionID(b); ok && s == sid {
			_ = syscall.Kill(pid, sig)
		}
	}
}

// sessionID parses field 6 (session) of /proc/<pid>/stat; the command name (field 2) may contain spaces and
// parentheses, so fields are counted after its last ')'.
func sessionID(stat []byte) (int, bool) {
	i := bytes.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	f := bytes.Fields(stat[i+1:]) // state ppid pgrp session ...
	if len(f) < 4 {
		return 0, false
	}
	n, err := strconv.Atoi(string(f[3]))
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}
