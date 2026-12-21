package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// takeOver ends an older konsole-attach and records this one, so only one
// session runs at a time. Phone SSH apps can keep old sessions open in the
// background, and landing in a stale one is confusing.
func takeOver() {
	// a per-user directory, never the shared /tmp
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		if d, err := os.UserCacheDir(); err == nil {
			dir = d
		} else {
			return
		}
	}
	pidFile := filepath.Join(dir, "konsole-attach.pid")
	self, _ := os.Executable()
	if b, err := os.ReadFile(pidFile); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil && pid != os.Getpid() {
			// only signal it if that pid still runs this program
			if exe, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe"); err == nil &&
				strings.TrimSuffix(exe, " (deleted)") == self {
				syscall.Kill(pid, syscall.SIGTERM)
			}
		}
	}
	f, err := os.OpenFile(pidFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return
	}
	f.WriteString(strconv.Itoa(os.Getpid()) + "\n")
	f.Close()
}
