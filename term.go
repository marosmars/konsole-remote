package main

// Minimal terminal layer: raw mode, line-diff rendering, input decoding.
// Every phone SSH client speaks xterm sequences, so no terminfo is needed.

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
	"golang.org/x/term"
)

const (
	enterSeq = "\x1b[?1049h\x1b[?25l\x1b[?7l\x1b[?1000h\x1b[?1006h\x1b[2J\x1b[3J"
	leaveSeq = "\x1b[?1000l\x1b[?1006l\x1b[?7h\x1b[?25h\x1b[?1049l"
)

// ---------------------------------------------------------------- styles

const (
	stNone   = "\x1b[0m"
	stBar    = "\x1b[0;38;5;252;48;5;236m"
	stBarB   = "\x1b[0;1;38;5;231;48;5;236m"
	stSelB   = "\x1b[0;1;38;5;231;48;5;24m"
	stDim    = "\x1b[0;38;5;245m"
	stAccent = "\x1b[0;38;5;39m"
	stError  = "\x1b[0;1;38;5;231;48;5;124m"
	stBox    = "\x1b[0;38;5;39;48;5;235m"
	stBoxB   = "\x1b[0;1;38;5;231;48;5;235m"
	stKey1   = "\x1b[0;1;38;5;231;48;5;238m"
	stKey2   = "\x1b[0;1;38;5;231;48;5;240m"
	stKeyHit = "\x1b[0;1;38;5;16;48;5;39m"
)

// ---------------------------------------------------------------- text

// isControl reports C0 and C1 control characters and DEL: never sent on to
// the client, where they could end or start escape sequences.
func isControl(r rune) bool { return r < ' ' || (r >= 0x7f && r <= 0x9f) }

// clean replaces control characters with spaces.
func clean(s string) string {
	if !strings.ContainsFunc(s, isControl) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if isControl(r) {
			return ' '
		}
		return r
	}, s)
}

func width(s string) int { return runewidth.StringWidth(s) }

// crop returns display columns [start, start+w) of s.
func crop(s string, start, w int) string {
	var b strings.Builder
	col := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if col >= start+w {
			break
		}
		if col >= start && col+rw <= start+w {
			b.WriteRune(r)
		}
		col += rw
	}
	return b.String()
}

// wrap folds s into rows of at most w columns, breaking at spaces where it can.
// Lines made only of box-drawing characters (rules, borders) are cropped instead.
func wrap(s string, w int) []string {
	if w <= 0 || width(s) <= w {
		return []string{s}
	}
	if isRule(s) {
		return []string{crop(s, 0, w)}
	}
	rs := []rune(s)
	var rows []string
	for _, ab := range wrapIdx(rs, w, 0) {
		rows = append(rows, string(rs[ab[0]:ab[1]]))
	}
	return rows
}

// wrapIdx splits rs into rune ranges of at most w columns; rows after the
// first are hang columns narrower, to leave room for a hanging indent.
func wrapIdx(rs []rune, w, hang int) [][2]int {
	var rows [][2]int
	pos := 0
	for pos < len(rs) {
		ww := w
		if len(rows) > 0 {
			ww = max(1, w-hang)
		}
		rest := rs[pos:]
		col, cut := 0, len(rest)
		for i, r := range rest {
			rw := runewidth.RuneWidth(r)
			if col+rw > ww {
				cut = max(1, i)
				break
			}
			col += rw
		}
		if cut < len(rest) && rest[cut] != ' ' {
			// break after the last space in the second half of the row
			for i := cut; i > cut/2; i-- {
				if rest[i-1] == ' ' {
					cut = i
					break
				}
			}
		}
		end := cut
		for end > 0 && rest[end-1] == ' ' {
			end--
		}
		rows = append(rows, [2]int{pos, pos + end})
		pos += cut
		for pos < len(rs) && rs[pos] == ' ' { // continuation rows start at a word
			pos++
		}
	}
	return rows
}

// srow is one display row: runes [a, b) of a styled line, after pad spaces.
type srow struct {
	l    sline
	a, b int
	pad  int
}

func wrapStyled(l sline, w int) []srow {
	s := string(l.r)
	if w <= 0 || width(s) <= w || isRule(s) {
		return []srow{{l, 0, len(l.r), 0}}
	}
	hang := hangIndent(l.r, w)
	var rows []srow
	for i, ab := range wrapIdx(l.r, w, hang) {
		pad := 0
		if i > 0 {
			pad = hang
		}
		rows = append(rows, srow{l, ab[0], ab[1], pad})
	}
	return rows
}

func isRule(s string) bool {
	for _, r := range s {
		if r != ' ' && (r < 0x2500 || r > 0x257f) {
			return false
		}
	}
	return true
}

// trimBottom cleans lines and drops trailing blank ones.
func trimBottom(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimRight(clean(l), " ")
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// cell is one column of a canvas row.
type cell struct {
	ch string // "" marks the right half of a wide character
	st string
}

type Canvas struct {
	w, h int
	c    [][]cell
}

func NewCanvas(w, h int) *Canvas {
	cv := &Canvas{w: w, h: h, c: make([][]cell, h)}
	for y := range cv.c {
		cv.c[y] = make([]cell, w)
		for x := range cv.c[y] {
			cv.c[y][x] = cell{" ", stNone}
		}
	}
	return cv
}

// Fill paints columns [x0, x1) of row y with spaces in a style.
func (cv *Canvas) Fill(y, x0, x1 int, st string) {
	if y < 0 || y >= cv.h {
		return
	}
	for x := max(0, x0); x < min(x1, cv.w); x++ {
		cv.c[y][x] = cell{" ", st}
	}
}

// Text writes text at (x, y), at most max columns (0: to the row end).
// It returns the column after the text.
func (cv *Canvas) Text(y, x int, st, text string, maxw int) int {
	if y < 0 || y >= cv.h {
		return x
	}
	limit := cv.w
	if maxw > 0 && x+maxw < limit {
		limit = x + maxw
	}
	for _, r := range clean(text) {
		rw := runewidth.RuneWidth(r)
		if rw == 0 {
			continue // combining marks: dropped, keeps the grid simple
		}
		if x+rw > limit {
			break
		}
		if x >= 0 {
			cv.put(y, x, string(r), rw, st)
		}
		x += rw
	}
	return x
}

// put writes a character of width rw at (x, y). It blanks what is left of a
// wide character it partly covers, so later columns stay in place.
func (cv *Canvas) put(y, x int, ch string, rw int, st string) {
	row := cv.c[y]
	if row[x].ch == "" && x > 0 { // right half of a wide char: drop its left half
		row[x-1] = cell{" ", row[x-1].st}
	}
	end := x + rw - 1
	if end+1 < len(row) && row[end+1].ch == "" { // our last cell held a wide char's left half
		row[end+1] = cell{" ", row[end+1].st}
	}
	row[x] = cell{ch, st}
	if rw == 2 {
		row[x+1] = cell{"", st}
	}
}

// Styled writes row r at (x, y), skipping its first skip columns (panning)
// and writing at most maxw columns (0: to the row end).
func (cv *Canvas) Styled(y, x int, r srow, skip, maxw int) {
	if y < 0 || y >= cv.h {
		return
	}
	limit := cv.w
	if maxw > 0 && x+maxw < limit {
		limit = x + maxw
	}
	x += r.pad
	col := 0
	for i := r.a; i < r.b; i++ {
		ch := r.l.r[i]
		if isControl(ch) {
			ch = ' '
		}
		rw := runewidth.RuneWidth(ch)
		if rw == 0 {
			continue
		}
		if col < skip {
			col += rw
			continue
		}
		if x+rw > limit {
			break
		}
		if x >= 0 {
			cv.put(y, x, string(ch), rw, r.l.st[i])
		}
		x += rw
		col += rw
	}
}

// Sub is a view of the canvas below row top; it shares the cells.
func (cv *Canvas) Sub(top int) *Canvas {
	return &Canvas{w: cv.w, h: cv.h - top, c: cv.c[top:]}
}

// Rows encodes the grid.
func (cv *Canvas) Rows() []string {
	out := make([]string, cv.h)
	var b strings.Builder
	for y, row := range cv.c {
		b.Reset()
		cur := ""
		if y == cv.h-1 && len(row) > 0 {
			// Leave the bottom-right cell empty. If the client draws a
			// character wider than we count, a full last row would wrap and
			// scroll the whole screen.
			row = row[:len(row)-1]
		}
		for _, c := range row {
			if c.ch == "" {
				continue
			}
			if c.st != cur {
				b.WriteString(c.st)
				cur = c.st
			}
			b.WriteString(c.ch)
		}
		out[y] = b.String() // no reset: Draw's erase fills the rest in the last style
	}
	return out
}

// ---------------------------------------------------------------- screen

type Screen struct {
	out   *bufio.Writer
	w, h  int
	prev  []string
	title string
	state *term.State
}

func OpenScreen() (*Screen, error) {
	st, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return nil, err
	}
	s := &Screen{out: bufio.NewWriterSize(os.Stdout, 64*1024), state: st}
	s.out.WriteString(enterSeq)
	s.Resize()
	return s, nil
}

func (s *Screen) Close() {
	s.out.WriteString(stNone + leaveSeq)
	s.out.Flush()
	term.Restore(int(os.Stdin.Fd()), s.state)
}

func (s *Screen) Resize() {
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w < 10 || h < 5 {
		w, h = 80, 24
	}
	s.w, s.h = w, h
	s.prev = nil
}

// Mouse turns mouse reporting on or off. Off, a tap goes to the client
// itself: Termux then opens its keyboard.
func (s *Screen) Mouse(on bool) {
	if on {
		s.out.WriteString("\x1b[?1000h\x1b[?1006h")
	} else {
		s.out.WriteString("\x1b[?1000l\x1b[?1006l")
	}
	s.out.Flush()
}

// SetTitle sets the terminal (window, tab, Termux session list) title.
func (s *Screen) SetTitle(t string) {
	if t == s.title {
		return
	}
	s.title = t
	s.out.WriteString("\x1b]0;" + clean(t) + "\x07")
}

// Draw writes the rows that changed since the last frame.
func (s *Screen) Draw(rows []string) {
	if len(s.prev) != len(rows) {
		s.prev = make([]string, len(rows))
		// 3J drops the client's own scrollback: once some phone clients have
		// one, they scroll it on swipes and stop sending the swipes on.
		s.out.WriteString(stNone + "\x1b[2J\x1b[3J")
		for i := range s.prev {
			s.prev[i] = "\x00" // force
		}
	}
	for y, r := range rows {
		if r == s.prev[y] {
			continue
		}
		s.out.WriteString("\x1b[" + strconv.Itoa(y+1) + ";1H")
		s.out.WriteString(r)
		s.out.WriteString("\x1b[K" + stNone) // erase fills to the edge in the row's last background
		s.prev[y] = r
	}
	s.out.Flush()
}

// ---------------------------------------------------------------- input

type Mouse struct {
	Button int // 0 left, 64 wheel up, 65 wheel down
	X, Y   int // 0-based
	Press  bool
}

type Event struct {
	Raw   string // bytes as received
	Key   string // decoded name: "up", "enter", "esc", "x", …
	Mouse *Mouse
}

var csiKeys = map[string]string{
	"A": "up", "B": "down", "C": "right", "D": "left", "H": "home", "F": "end",
	"Z": "backtab", "5~": "pgup", "6~": "pgdn", "1~": "home", "4~": "end",
	"P": "f1", "11~": "f1", "Q": "f2", "12~": "f2",
}

// nextEvent decodes one event from buf. ok=false means "need more bytes"
// (unless final, when the bytes are taken as they are).
func nextEvent(buf []byte, final bool) (ev Event, n int, ok bool) {
	if len(buf) == 0 {
		return ev, 0, false
	}
	if buf[0] == 0x1b {
		if len(buf) == 1 {
			if final {
				return Event{Raw: "\x1b", Key: "esc"}, 1, true
			}
			return ev, 0, false
		}
		if buf[1] == '[' && len(buf) >= 3 && buf[2] == 'M' {
			// X10 mouse report (older clients): ESC [ M <button+32> <x+33> <y+33>.
			if len(buf) < 6 {
				if final {
					return Event{Raw: string(buf)}, len(buf), true
				}
				return ev, 0, false
			}
			b := int(buf[3]) - 32
			m := &Mouse{Button: b &^ 3, X: int(buf[4]) - 33, Y: int(buf[5]) - 33, Press: b&3 != 3}
			if b >= 64 {
				m.Button = b // wheel: 64 up, 65 down
			}
			return Event{Raw: string(buf[:6]), Mouse: m}, 6, true
		}
		if buf[1] == '[' && len(buf) >= 3 && buf[2] == '[' {
			// Linux console function keys (some phone clients): ESC [ [ A … ESC [ [ E = F1 … F5.
			if len(buf) < 4 {
				if final {
					return Event{Raw: string(buf)}, len(buf), true
				}
				return ev, 0, false
			}
			ev = Event{Raw: string(buf[:4])}
			if buf[3] >= 'A' && buf[3] <= 'E' {
				ev.Key = "f" + string(rune('1'+buf[3]-'A'))
			}
			return ev, 4, true
		}
		if buf[1] == '[' || buf[1] == 'O' {
			// CSI / SS3: parameters 0x30–0x3f, then a final byte 0x40–0x7e.
			i := 2
			for i < len(buf) && buf[i] >= 0x20 && buf[i] <= 0x3f {
				i++
			}
			if i >= len(buf) {
				if final {
					return Event{Raw: string(buf)}, len(buf), true
				}
				return ev, 0, false
			}
			if buf[i] < 0x40 || buf[i] > 0x7e {
				// not a valid final byte: a lone Esc, then reparse the rest
				return Event{Raw: "\x1b", Key: "esc"}, 1, true
			}
			raw := string(buf[:i+1])
			params, fin := string(buf[2:i]), string(buf[i])
			ev = Event{Raw: raw}
			if buf[1] == '[' && strings.HasPrefix(params, "<") && (fin == "M" || fin == "m") {
				f := strings.Split(params[1:], ";")
				if len(f) == 3 {
					b, _ := strconv.Atoi(f[0])
					x, _ := strconv.Atoi(f[1])
					y, _ := strconv.Atoi(f[2])
					ev.Mouse = &Mouse{Button: b, X: x - 1, Y: y - 1, Press: fin == "M"}
				}
				return ev, i + 1, true
			}
			ev.Key = csiKeys[params+fin]
			return ev, i + 1, true
		}
		// Alt+key
		return Event{Raw: string(buf[:2])}, 2, true
	}
	switch buf[0] {
	case '\r', '\n':
		return Event{Raw: string(buf[:1]), Key: "enter"}, 1, true
	case '\t':
		return Event{Raw: "\t", Key: "tab"}, 1, true
	}
	if buf[0] < 0x20 || buf[0] == 0x7f {
		return Event{Raw: string(buf[:1]), Key: string(buf[:1])}, 1, true
	}
	if !utf8.FullRune(buf) && !final {
		return ev, 0, false
	}
	r, size := utf8.DecodeRune(buf)
	return Event{Raw: string(buf[:size]), Key: string(r)}, size, true
}
