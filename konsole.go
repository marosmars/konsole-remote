package main

// Access to running Konsole sessions over the D-Bus session bus.

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	sessionIface   = "org.kde.konsole.Session"
	windowIface    = "org.kde.konsole.Window"
	accessDenied   = "org.freedesktop.DBus.Error.AccessDenied"
	displayedTitle = int32(1) // Konsole Session::TitleRole: what the tab shows
	callTimeout    = 2 * time.Second
)

var (
	serviceRe       = regexp.MustCompile(`^org\.kde\.konsole(-\d+)?$`)
	errInputBlocked = errors.New("Konsole blocks typing over D-Bus. Set [KonsoleWindow] " +
		"EnableSecuritySensitiveDBusAPI=true in ~/.config/konsolerc, then restart Konsole.")
)

type Session struct {
	ID      string // "<service>|<number>"
	Title   string
	Process string // foreground program, e.g. "bash" or "claude"
}

// isClaude reports whether the tab runs Claude Code.
func (s Session) isClaude() bool { return s.Process == "claude" }

func (s Session) Label() string {
	if s.Title != "" {
		return s.Title
	}
	if s.Process != "" {
		return s.Process
	}
	return "(untitled)"
}

type Konsole struct {
	conn *dbus.Conn
	only string // KONSOLE_REMOTE_SERVICE: limit to one Konsole instance, e.g. a scratch one for testing
}

func NewKonsole() (*Konsole, error) {
	// An SSH login may lack DBUS_SESSION_BUS_ADDRESS: use the systemd user bus.
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			dir = fmt.Sprintf("/run/user/%d", os.Getuid())
		}
		if _, err := os.Stat(dir + "/bus"); err == nil {
			os.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+dir+"/bus")
		}
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	return &Konsole{conn: conn, only: os.Getenv("KONSOLE_REMOTE_SERVICE")}, nil
}

func (k *Konsole) call(service, path, method string, out any, args ...any) error {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	call := k.conn.Object(service, dbus.ObjectPath(path)).CallWithContext(ctx, method, 0, args...)
	if call.Err != nil {
		return call.Err
	}
	if out == nil {
		return nil
	}
	return call.Store(out)
}

func (k *Konsole) services() []string {
	var names []string
	if err := k.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus.ListNames", &names); err != nil {
		return nil
	}
	var out []string
	for _, n := range names {
		if serviceRe.MatchString(n) && (k.only == "" || n == k.only) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func (k *Konsole) children(service, path string) []int {
	var doc string
	if err := k.call(service, path, "org.freedesktop.DBus.Introspectable.Introspect", &doc); err != nil {
		return nil
	}
	var node struct {
		Nodes []struct {
			Name string `xml:"name,attr"`
		} `xml:"node"`
	}
	if xml.Unmarshal([]byte(doc), &node) != nil {
		return nil
	}
	var out []int
	for _, n := range node.Nodes {
		if v, err := strconv.Atoi(n.Name); err == nil {
			out = append(out, v)
		}
	}
	sort.Ints(out)
	return out
}

func processName(pid int32) string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Sessions lists every tab of every Konsole instance, in window and tab order.
func (k *Konsole) Sessions() []Session {
	var out []Session
	for _, svc := range k.services() {
		listed := map[int]bool{}
		var order []int
		for _, w := range k.children(svc, "/Windows") {
			var list []string
			if k.call(svc, fmt.Sprintf("/Windows/%d", w), windowIface+".sessionList", &list) != nil {
				continue
			}
			for _, s := range list {
				if n, err := strconv.Atoi(s); err == nil {
					listed[n] = true
					order = append(order, n)
				}
			}
		}
		for _, n := range k.children(svc, "/Sessions") { // tabs no window lists
			if !listed[n] {
				order = append(order, n)
			}
		}
		for _, n := range order {
			path := fmt.Sprintf("/Sessions/%d", n)
			var title string
			var pid int32
			if k.call(svc, path, sessionIface+".title", &title, displayedTitle) != nil {
				continue // tab closed while we listed it
			}
			k.call(svc, path, sessionIface+".foregroundProcessId", &pid)
			out = append(out, Session{
				ID: fmt.Sprintf("%s|%d", svc, n), Title: title, Process: processName(pid),
			})
		}
	}
	return out
}

func splitID(id string) (string, string, error) {
	i := strings.LastIndexByte(id, '|')
	if i < 0 {
		return "", "", fmt.Errorf("bad session id %q", id)
	}
	return id[:i], "/Sessions/" + id[i+1:], nil
}

// Screen returns the visible lines of a tab.
func (k *Konsole) Screen(id string) ([]string, error) {
	svc, path, err := splitID(id)
	if err != nil {
		return nil, err
	}
	var lines []string
	err = k.call(svc, path, sessionIface+".getAllDisplayedTextList", &lines, false)
	return lines, err
}

// Send types text into a tab, as if typed on the desktop keyboard.
func (k *Konsole) Send(id, text string) error {
	svc, path, err := splitID(id)
	if err != nil {
		return err
	}
	err = k.call(svc, path, sessionIface+".sendText", nil, text)
	var de dbus.Error
	if errors.As(err, &de) && de.Name == accessDenied {
		return errInputBlocked
	}
	return err
}
