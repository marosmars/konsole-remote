// konsole-attach: use your open Konsole tabs from another terminal, typically
// an SSH session from a phone: a strip of all tabs, the shown tab below it,
// and everything typed goes to that tab.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
)

// exitSettings is the exit status that asks the phone-side launcher (k) to
// open its connection settings.
const exitSettings = 3

func main() { os.Exit(run()) }

func run() int {
	keys := flag.Bool("keys", true, "show the tappable key bar (needs a client with mouse support)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: konsole-attach [-keys=false]\n\nShow your Konsole tabs and type into them. F1 next tab, F2 or Ctrl-] menu.")
		flag.PrintDefaults()
	}
	flag.Parse()
	// With a forced command in authorized_keys the client can't pass flags,
	// but sshd puts what it asked for in SSH_ORIGINAL_COMMAND: "termux" (show
	// only the keys Termux's own key row lacks) or "nokeys" (no key bar).
	orig := os.Getenv("SSH_ORIGINAL_COMMAND")
	if strings.Contains(orig, "nokeys") {
		*keys = false
	}
	termux := strings.Contains(orig, "termux")

	// Small footprint: one OS thread for Go code, frequent GC, low memory cap.
	runtime.GOMAXPROCS(1)
	debug.SetGCPercent(20)
	debug.SetMemoryLimit(8 << 20)

	k, err := NewKonsole()
	if err != nil {
		fmt.Fprintln(os.Stderr, "konsole-attach: D-Bus:", err)
		return 1
	}
	scr, err := OpenScreen()
	if err != nil {
		fmt.Fprintln(os.Stderr, "konsole-attach: needs a terminal:", err)
		return 1
	}
	defer scr.Close()
	// A panic in this goroutine still runs the deferred Close above, so the
	// client's terminal is restored before the crash.
	takeOver() // only once this session works: a stray non-tty login must not end the live one

	app := NewApp(k, scr, *keys)
	if termux {
		// Termux has its own key row (⌨ Esc Tab Ctrl Alt arrows) and sends
		// taps: show only the keys it lacks, from the start.
		app.termux, app.mouseSeen = true, true
	}

	// KONSOLE_REMOTE_LOG=<file>: log raw input bytes, to see what a phone client sends.
	var logf *os.File
	if p := os.Getenv("KONSOLE_REMOTE_LOG"); p != "" {
		if f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			logf = f
			defer f.Close()
		}
	}

	in := make(chan []byte, 16)
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				close(in)
				return
			}
			b := make([]byte, n)
			copy(b, buf[:n])
			in <- b
		}
	}()
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGHUP)

	timer := time.NewTimer(0)
	var escTimer <-chan time.Time
	for !app.quit {
		next := app.poll(time.Now())
		app.render()
		if app.quit {
			break
		}
		timer.Reset(max(time.Millisecond, time.Until(next)))
		select {
		case b, ok := <-in:
			if !ok {
				return 0 // the SSH session closed
			}
			if logf != nil {
				fmt.Fprintf(logf, "%s in %q\n", time.Now().Format("15:04:05.000"), b)
			}
			app.pending = append(app.pending, b...)
			app.input(false)
			escTimer = nil
			if len(app.pending) > 0 { // half an escape sequence: wait briefly for the rest
				escTimer = time.After(escTimeout)
			}
		case <-escTimer:
			escTimer = nil
			app.input(true)
		case <-winch:
			scr.Resize()
			app.resized()
		case <-stop:
			return 0
		case <-timer.C:
		}
	}
	return app.exitCode
}
