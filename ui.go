package main

import (
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	menuKey     = "\x1d" // Ctrl-]
	listPoll    = time.Second
	fastPoll    = 120 * time.Millisecond
	slowPoll    = 500 * time.Millisecond
	busyFor     = 3 * time.Second // poll fast this long after typing or a change
	liveFor     = 3 * time.Second
	messageFor  = 5 * time.Second
	escTimeout  = 60 * time.Millisecond // phone links can split a sequence
	wheelStep   = 3
	hitFlashFor = 150 * time.Millisecond
	kbdWait     = 6 * time.Second // ⌨: how long a tap may open the keyboard
)

type mode int

const (
	modeAttached mode = iota
	modeMenu
)

type activity struct {
	sig     string
	changed time.Time
}

// hit is a tappable area of the last frame.
type hit struct {
	y, x0, x1 int
	action    string
}

type keyButton struct{ label, action string }

// Actions starting with "send:" type their bytes into the tab. Wrap / pan
// lives in the status line, not here.
var keyBar = []keyButton{
	{"≡", "menu"}, {"Esc", "send:\x1b"}, {"Tab", "send:\t"}, {"S-Tab", "send:\x1b[Z"},
	{"↑", "send:\x1b[A"}, {"↓", "send:\x1b[B"}, {"⏎", "send:\r"}, {"^C", "send:\x03"}, {"✕", "quit"},
}

// termuxBar holds only the keys that Termux's own key row lacks. That row
// shows only with the phone keyboard.
var termuxBar = []keyButton{
	{"≡", "menu"}, {"S-Tab", "send:\x1b[Z"}, {"⏎", "send:\r"}, {"^C", "send:\x03"}, {"✕", "quit"},
}

// termuxNoKbdBar is for Termux with the keyboard (and so its key row)
// hidden: keys to answer prompts and menus, and ⌨ to bring the keyboard back.
var termuxNoKbdBar = []keyButton{
	{"⌨", "kbd"}, {"≡", "menu"}, {"Esc", "send:\x1b"}, {"S-Tab", "send:\x1b[Z"},
	{"↑", "send:\x1b[A"}, {"↓", "send:\x1b[B"}, {"⏎", "send:\r"}, {"^C", "send:\x03"}, {"✕", "quit"},
}

type App struct {
	k   *Konsole
	scr *Screen

	sessions []Session
	act      map[string]*activity
	screens  map[string][]string
	sel      int // index of the shown tab in sessions
	bgNext   int // the background tab read next

	mode    mode
	sid     string // the shown tab; it gets everything typed
	wrapSet bool   // the user picked wrap or pan for this tab
	wrapOn  bool
	panX    int
	scroll  int // rows above the bottom (0: follow)
	cols    int // widest line seen in the tab

	bar       []keyButton // the key bar's buttons
	keybar    bool        // allowed by the -keys flag
	termux    bool        // the client is Termux (see termuxBar)
	maxH      int         // tallest screen seen: the phone keyboard is hidden
	mouseOff  time.Time   // mouse reporting is off until the keyboard opens, or this time
	mouseSeen bool        // the client sends taps: show touch controls
	hits      []hit
	hitTop    int // row offset of the canvas being drawn
	flash     string
	flashTill time.Time
	msg       string
	msgErr    bool
	msgTill   time.Time

	lastInput, lastChange time.Time
	nextList, nextScreen  time.Time
	pending               []byte
	quit                  bool
	exitCode              int
}

func NewApp(k *Konsole, scr *Screen, keybar bool) *App {
	return &App{k: k, scr: scr, keybar: keybar, mode: modeAttached, bar: keyBar,
		act: map[string]*activity{}, screens: map[string][]string{}}
}

// ---------------------------------------------------------------- data

func (a *App) say(text string, isErr bool) {
	a.msg, a.msgErr, a.msgTill = text, isErr, time.Now().Add(messageFor)
}

func (a *App) refreshList() {
	cur := ""
	if a.sel < len(a.sessions) {
		cur = a.sessions[a.sel].ID
	}
	a.sessions = a.k.Sessions()
	ids := map[string]bool{}
	for i, s := range a.sessions {
		ids[s.ID] = true
		if s.ID == cur {
			a.sel = i
		}
	}
	a.sel = max(0, min(a.sel, len(a.sessions)-1))
	if a.session(a.sid) == nil && len(a.sessions) > 0 {
		a.open(a.sessions[a.sel].ID) // start, or the tab closed: show a neighbour
	}
	for id := range a.act {
		if !ids[id] {
			delete(a.act, id)
			delete(a.screens, id)
		}
	}
}

func (a *App) readScreen(id string) bool {
	lines, err := a.k.Screen(id)
	if err != nil {
		return false
	}
	// While the user reads scrolled-up text, keep the shown screen still: it
	// reads better, and it spares the client constant full redraws (one
	// phone client corrupted its connection under them). Activity is still
	// tracked.
	if !(id == a.sid && a.scroll > 0 && a.screens[id] != nil) {
		a.screens[id] = lines
	}
	sig := strings.Join(lines, "\n")
	st := a.act[id]
	if st == nil {
		a.act[id] = &activity{sig: sig}
		return true
	}
	if sig != st.sig {
		st.sig, st.changed = sig, time.Now()
		if id == a.sid {
			a.lastChange = st.changed
		}
	}
	return true
}

func (a *App) session(id string) *Session {
	for i := range a.sessions {
		if a.sessions[i].ID == id {
			return &a.sessions[i]
		}
	}
	return nil
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// stateLabel is "● live", "idle 4m", or "" before the tab has changed.
func (a *App) stateLabel(id string) string {
	st := a.act[id]
	if st == nil || st.changed.IsZero() {
		return ""
	}
	idle := time.Since(st.changed)
	if idle < liveFor {
		return "● live"
	}
	return "idle " + ago(idle)
}

// ---------------------------------------------------------------- actions

// open shows a tab; it gets everything typed.
func (a *App) open(id string) {
	for i, s := range a.sessions {
		if s.ID == id {
			a.sel = i
		}
	}
	a.mode, a.sid = modeAttached, id
	a.wrapSet, a.panX, a.scroll, a.cols = false, 0, 0, 0
	a.nextScreen = time.Time{}
	a.lastChange = time.Now()
}

// step moves to the next or previous tab.
func (a *App) step(delta int) {
	if len(a.sessions) == 0 {
		return
	}
	i := 0
	for j, s := range a.sessions {
		if s.ID == a.sid {
			i = j
		}
	}
	a.open(a.sessions[(i+delta+len(a.sessions))%len(a.sessions)].ID)
}

func (a *App) send(text string) {
	if text == "" || a.sid == "" {
		return
	}
	if err := a.k.Send(a.sid, text); err != nil {
		a.say(err.Error(), true)
	}
	a.scroll = 0
	a.lastInput = time.Now()
	a.nextScreen = time.Now().Add(30 * time.Millisecond) // let the shell echo first
}

func (a *App) wrapMode() bool {
	if a.wrapSet {
		return a.wrapOn
	}
	return a.cols > a.scr.w-1
}

func (a *App) toggleWrap() {
	a.wrapOn, a.wrapSet = !a.wrapMode(), true
	a.panX, a.scroll = 0, 0
}

func (a *App) action(act string) {
	a.flash, a.flashTill = act, time.Now().Add(hitFlashFor)
	switch {
	case strings.HasPrefix(act, "send:"):
		a.send(strings.TrimPrefix(act, "send:"))
	case strings.HasPrefix(act, "open:"):
		a.open(strings.TrimPrefix(act, "open:"))
	case act == "menu":
		a.mode = modeMenu
	case act == "wrap":
		a.toggleWrap()
	case act == "follow":
		a.scroll = 0
	case act == "panl":
		a.panX = max(0, a.panX-a.scr.w/2)
	case act == "panr":
		a.panX = min(max(0, a.cols-(a.scr.w-1)), a.panX+a.scr.w/2)
	case act == "reload":
		a.nextList = time.Time{}
	case act == "quit":
		a.quit = true
	case act == "kbd":
		// Let the next tap reach Termux, which opens its keyboard; the
		// resize that follows turns mouse reporting back on.
		a.scr.Mouse(false)
		a.mouseOff = time.Now().Add(kbdWait)
		a.say("Tap anywhere to open the keyboard.", false)
	}
}

// resized handles a new screen size, e.g. the phone keyboard opening.
func (a *App) resized() {
	if !a.mouseOff.IsZero() {
		a.scr.Mouse(true)
		a.mouseOff = time.Time{}
		a.msg = ""
	}
}

// ---------------------------------------------------------------- input

func (a *App) input(final bool) {
	var typed strings.Builder
	flush := func() {
		a.send(typed.String())
		typed.Reset()
	}
	for len(a.pending) > 0 {
		ev, n, ok := nextEvent(a.pending, final)
		if !ok {
			break
		}
		a.pending = a.pending[n:]
		if ev.Mouse != nil {
			flush()
			a.mouse(ev.Mouse)
			continue
		}
		switch a.mode {
		case modeAttached:
			if ev.Raw == menuKey || ev.Key == "f2" {
				flush()
				a.mode = modeMenu
				continue
			}
			if ev.Key == "f1" {
				flush()
				a.step(1)
				continue
			}
			typed.WriteString(ev.Raw)
		case modeMenu:
			a.menuKey(ev)
		}
		if a.quit {
			return
		}
	}
	flush()
}

// touch reports whether to draw tappable controls.
func (a *App) touch() bool { return a.keybar && a.mouseSeen }

func (a *App) mouse(m *Mouse) {
	if m.Button == 0 && m.Press {
		a.mouseSeen = true // taps arrive: the client can use the touch controls
	}
	switch {
	case m.Button == 64 && m.Press: // wheel / swipe up
		a.scroll += wheelStep
	case m.Button == 65 && m.Press:
		a.scroll = max(0, a.scroll-wheelStep)
	case m.Button == 0 && m.Press:
		menuOpen := a.mode == modeMenu
		if menuOpen {
			a.mode = modeAttached // any tap closes the menu
		}
		// last drawn is on top: the menu's rows before what lies under them
		for i := len(a.hits) - 1; i >= 0; i-- {
			h := a.hits[i]
			if h.y != m.Y || m.X < h.x0 || m.X >= h.x1 {
				continue
			}
			switch {
			case strings.HasPrefix(h.action, "mkey:"):
				a.menuKey(Event{Key: strings.TrimPrefix(h.action, "mkey:")})
			case h.action == "menu" && menuOpen:
				// ≡ again: the menu just closed, leave it closed
			default:
				a.action(h.action)
			}
			return
		}
	}
}

func (a *App) menuKey(ev Event) {
	a.mode = modeAttached
	switch ev.Key {
	case "esc", "f2":
	case "r":
		a.nextList = time.Time{}
	case "q":
		a.quit = true
	case "c":
		a.quit, a.exitCode = true, exitSettings
	case "n":
		a.step(1)
	case "p":
		a.step(-1)
	case "w":
		a.toggleWrap()
	case "f":
		a.scroll, a.panX = 0, 0
	case "k":
		a.keybar = !a.keybar
		a.mouseSeen = true
	case "]":
		a.send(menuKey)
	case "t":
		a.send("\t")
	case "left":
		a.action("panl")
		a.mode = modeMenu
	case "right":
		a.action("panr")
		a.mode = modeMenu
	case "up", "pgup":
		a.scroll += map[string]int{"up": 1, "pgup": a.scr.h / 2}[ev.Key]
		a.mode = modeMenu
	case "down", "pgdn":
		a.scroll = max(0, a.scroll-map[string]int{"down": 1, "pgdn": a.scr.h / 2}[ev.Key])
		a.mode = modeMenu
	default:
		if ev.Raw == menuKey {
			a.send(menuKey)
		}
	}
}

// ---------------------------------------------------------------- polling

// poll reads what is due and returns when it next needs to run.
func (a *App) poll(now time.Time) time.Time {
	if !now.Before(a.nextList) {
		was := a.sid
		a.refreshList()
		if was != "" && a.sid != was { // refreshList moved to a neighbour
			a.say("That tab closed.", true)
		}
		// live / idle state of the other tabs: one per tick, so a slow
		// Konsole doesn't stall the shown tab
		if n := len(a.sessions); n > 0 {
			a.bgNext = (a.bgNext + 1) % n
			if id := a.sessions[a.bgNext].ID; id != a.sid {
				a.readScreen(id)
			}
		}
		a.nextList = now.Add(listPoll)
	}
	if a.sid != "" && !now.Before(a.nextScreen) {
		if !a.readScreen(a.sid) {
			// Konsole busy, or the tab closed: let the next list refresh
			// tell (refreshList shows a neighbour if the tab is gone).
			a.nextList = now
		}
		busy := now.Sub(a.lastInput) < busyFor || now.Sub(a.lastChange) < busyFor
		a.nextScreen = now.Add(map[bool]time.Duration{true: fastPoll, false: slowPoll}[busy])
	}
	if !a.mouseOff.IsZero() && !now.Before(a.mouseOff) { // no tap came: take taps back
		a.resized()
	}
	next := a.nextList
	if !a.mouseOff.IsZero() && a.mouseOff.Before(next) {
		next = a.mouseOff
	}
	if a.sid != "" && a.nextScreen.Before(next) {
		next = a.nextScreen
	}
	for _, t := range []time.Time{a.msgTill, a.flashTill} {
		if t.After(now) && t.Before(next) {
			next = t
		}
	}
	return next
}

// ---------------------------------------------------------------- drawing

func (a *App) render() {
	a.hits = a.hits[:0]
	cv := NewCanvas(a.scr.w, a.scr.h)
	a.drawAttached(cv)
	if a.mode == modeMenu {
		a.drawMenu(cv)
	}
	a.drawMessage(cv)
	title := "konsole"
	if t := a.session(a.sid); t != nil {
		title += ": " + t.Label()
	}
	a.scr.SetTitle(title)
	a.scr.Draw(cv.Rows())
}

func (a *App) addHit(y, x0, x1 int, act string) {
	a.hits = append(a.hits, hit{y + a.hitTop, x0, x1, act})
}

// keyRows is the height of the key bar: three rows give a big tap target
// with the label centred.
const keyRows = 3

// buttons draws a bar of keyRows-high buttons whose top row is y. Widths
// are nearly equal: a label longer than 3 columns gets a little more, so
// "S-Tab" still fits on a narrow phone.
func (a *App) buttons(cv *Canvas, y int, btns []keyButton) {
	w := cv.w
	weight := func(b keyButton) int { return max(width(b.label), 3) + 2 }
	total := 0
	for _, b := range btns {
		total += weight(b)
	}
	x, sum := 0, 0
	for i, b := range btns {
		sum += weight(b)
		x1 := sum * w / total
		st := stKey1
		if i%2 == 1 {
			st = stKey2
		}
		if a.flash == b.action && time.Now().Before(a.flashTill) {
			st = stKeyHit
		}
		for r := 0; r < keyRows; r++ {
			cv.Fill(y+r, x, x1, st)
			a.addHit(y+r, x, x1, b.action)
		}
		lw := width(b.label)
		cv.Text(y+keyRows/2, x+max(0, (x1-x-lw)/2), st, b.label, x1-x)
		x = x1
	}
}

// tabRows is the height of the tab strip: two rows make an easy tap target.
const tabRows = 2

// drawTabs draws the tab strip: every tab as "n title" over its program and
// state, the shown one highlighted.
func (a *App) drawTabs(cv *Canvas, y int) {
	w := cv.w
	for r := 0; r < tabRows; r++ {
		cv.Fill(y+r, 0, w, stBar)
	}
	n := len(a.sessions)
	if n == 0 {
		cv.Text(y, 1, stBar, "No Konsole tabs found", 0)
		return
	}
	// Show as many tabs as fit at minTab columns each, scrolled so the
	// shown tab is among them; ‹ › mark tabs off either side.
	const minTab = 8
	vis := max(1, min(n, w/minTab))
	first := min(max(0, a.sel-vis/2), n-vis)
	each := w / vis
	x := 0
	for i := first; i < first+vis; i++ {
		s := a.sessions[i]
		st, sub, dot := stBar, "\x1b[0;38;5;245;48;5;236m", "\x1b[0;1;38;5;41;48;5;236m"
		if s.ID == a.sid {
			st, sub, dot = stSelB, "\x1b[0;38;5;153;48;5;24m", "\x1b[0;1;38;5;41;48;5;24m"
		}
		end := min(w, x+each)
		if i == first+vis-1 {
			end = w
		}
		for r := 0; r < tabRows; r++ {
			cv.Fill(y+r, x, end, st)
			a.addHit(y+r, x, end, "open:"+s.ID)
		}
		cv.Text(y, x+1, st, fmt.Sprintf("%d %s", i+1, tabName(s)), max(1, end-x-2))
		state := a.stateLabel(s.ID)
		info := s.Process
		if state == "● live" {
			tx := cv.Text(y+1, x+1, dot, "●", 1)
			cv.Text(y+1, tx+1, sub, info, max(1, end-tx-2))
		} else {
			if state != "" {
				info += " " + strings.TrimPrefix(state, "idle ")
			}
			cv.Text(y+1, x+1, sub, info, max(1, end-x-2))
		}
		if i < first+vis-1 && s.ID != a.sid && a.sessions[i+1].ID != a.sid {
			for r := 0; r < tabRows; r++ {
				cv.Text(y+r, end-1, stDim+"\x1b[48;5;236m", "│", 1)
			}
		}
		x = end
	}
	if first > 0 {
		cv.Text(y, 0, stAccent+"\x1b[48;5;236m", "‹", 1)
	}
	if first+vis < n {
		cv.Text(y, w-1, stAccent+"\x1b[48;5;236m", "›", 1)
	}
}

// tabName shortens a tab title for the strip: "docs : claude" → "docs".
func tabName(s Session) string {
	name := s.Label()
	if before, _, ok := strings.Cut(name, " : "); ok && before != "" {
		name = before
	}
	return name
}

// keyBar picks the key bar's buttons. In Termux, a screen as tall as it has
// been means the keyboard, and with it Termux's key row, is hidden.
func (a *App) keyBar() []keyButton {
	if !a.termux {
		return a.bar
	}
	a.maxH = max(a.maxH, a.scr.h)
	if a.scr.h >= a.maxH {
		return termuxNoKbdBar
	}
	return termuxBar
}

func (a *App) drawAttached(cv *Canvas) {
	a.drawTabs(cv, 0)
	cv = cv.Sub(tabRows) // everything below the strip
	a.hitTop = tabRows
	defer func() { a.hitTop = 0 }()
	w, h := cv.w, cv.h
	// Text keeps off the last column: some clients (Termux at some font
	// sizes) report one column more than fully fits on the screen.
	cw := max(1, w-1)
	contentRows := h - 1
	if a.touch() {
		contentRows -= keyRows
	}
	src := trimBottom(a.screens[a.sid])
	for _, l := range src {
		a.cols = max(a.cols, width(l))
	}
	claude := false
	if s := a.session(a.sid); s != nil {
		claude = s.isClaude()
	}
	wrapOn := a.wrapMode()
	var content []srow
	for _, l := range highlight(src, claude) {
		if wrapOn {
			content = append(content, wrapStyled(l, cw)...)
		} else {
			content = append(content, srow{l, 0, len(l.r), 0})
		}
	}
	a.scroll = min(a.scroll, max(0, len(content)-contentRows))
	end := len(content) - a.scroll
	start := max(0, end-contentRows)
	maxX := 0
	if !wrapOn {
		maxX = max(0, a.cols-cw)
		a.panX = min(a.panX, maxX)
	}
	for y := 0; y < contentRows && start+y < end; y++ {
		skip := 0
		if !wrapOn {
			skip = a.panX
		}
		cv.Styled(y, 0, content[start+y], skip, cw)
	}
	if !wrapOn {
		// Pan by tapping: the left quarter of the content moves left, the
		// right quarter right (phone clients don't send sideways swipes).
		zone := max(2, w/4)
		for y := 0; y < contentRows; y++ {
			if a.panX > 0 {
				cv.Text(y, 0, stAccent, "‹", 1)
				a.addHit(y, 0, zone, "panl")
			}
			if a.panX < maxX {
				cv.Text(y, w-1, stAccent, "›", 1)
				a.addHit(y, w-zone, w, "panr")
			}
		}
	}

	// status bar
	y := contentRows
	title := "?"
	if s := a.session(a.sid); s != nil {
		title = s.Label()
	}
	// right side: [paused ↓N] [wrap|pan] chips, tappable; hints without touch
	var info []string
	if a.scroll > 0 {
		info = append(info, fmt.Sprintf("paused ↓%d", a.scroll))
	}
	if !a.touch() {
		info = append(info, "F1 tab  F2 menu")
	}
	mode := " wrap "
	if !wrapOn {
		mode = " pan "
		if maxX > 0 {
			mode = fmt.Sprintf(" pan %d/%d ", a.panX, maxX)
		}
	}
	right := strings.Join(info, " ")
	cv.Fill(y, 0, w, stBar)
	cv.Text(y, 0, "\x1b[0;1;38;5;39;48;5;236m", "▌", 1)
	x := cv.Text(y, 2, stBarB, title, max(1, w-width(right)-width(mode)-6))
	if a.stateLabel(a.sid) == "● live" {
		cv.Text(y, x+1, "\x1b[0;1;38;5;41;48;5;236m", "●", 1)
	}
	mx := w - width(mode)
	cv.Text(y, mx, stKey2, mode, 0)
	a.addHit(y, mx, w, "wrap")
	if right != "" {
		rx := mx - width(right) - 1
		cv.Text(y, rx, stBar, right, 0)
		if a.scroll > 0 {
			a.addHit(y, rx, mx, "follow")
		}
	}
	if a.touch() {
		a.buttons(cv, h-keyRows, a.keyBar())
	}
}

// menuTap maps a menu row to the key a tap on it presses.
var menuTap = map[string]string{
	"c": "c", "n p": "n", "r": "r", "w": "w", "f": "f", "k": "k", "t": "t", "]": "]", "Esc": "esc", "q": "q",
}

var menuItems = [][2]string{
	{"c", "connection settings (phone)"},
	{"n p", "next / prev tab (F1: next)"}, {"r", "reload tab list"},
	{"w", "wrap / pan"}, {"← →", "pan sideways"}, {"↑ ↓", "scroll"}, {"f", "follow bottom"},
	{"k", "key bar on/off"}, {"t", "send Tab"}, {"]", "send ^] to the tab"}, {"Esc", "close this menu"},
	{"q", "quit"},
}

// viaAddr is the desktop address the SSH client connected to.
func viaAddr() string {
	f := strings.Fields(os.Getenv("SSH_CONNECTION"))
	if len(f) < 3 {
		return ""
	}
	return f[2]
}

func (a *App) drawMenu(cv *Canvas) {
	w, h := cv.w, cv.h
	inner := 0
	for _, it := range menuItems {
		inner = max(inner, 6+width(it[1]))
	}
	bw := min(w, inner+4)
	bh := len(menuItems) + 2
	x0, y0 := max(0, (w-bw)/2), max(0, (h-1-bh)/2)
	for y := y0; y < y0+bh; y++ {
		cv.Fill(y, x0, x0+bw, stBox)
		cv.Text(y, x0, stBox, "│", 1)
		cv.Text(y, x0+bw-1, stBox, "│", 1)
	}
	cv.Text(y0, x0, stBox, "╭"+strings.Repeat("─", bw-2)+"╮", 0)
	cv.Text(y0, x0+2, stBoxB, " menu ", 0)
	if via := viaAddr(); via != "" {
		t := " via " + via + " "
		cv.Text(y0, x0+bw-2-width(t), stBox, t, 0)
	}
	cv.Text(y0+bh-1, x0, stBox, "╰"+strings.Repeat("─", bw-2)+"╯", 0)
	for y := y0; y < y0+bh; y++ { // taps on the box never reach what's under it
		a.addHit(y, x0, x0+bw, "none")
	}
	for i, it := range menuItems {
		cv.Text(y0+1+i, x0+2, stBoxB, it[0], 4)
		cv.Text(y0+1+i, x0+7, stBox, it[1], bw-9)
		if k := menuTap[it[0]]; k != "" {
			a.addHit(y0+1+i, x0, x0+bw, "mkey:"+k)
		}
	}
}

func (a *App) drawMessage(cv *Canvas) {
	if a.msg == "" || time.Now().After(a.msgTill) {
		a.msg = ""
		return
	}
	lines := wrap(a.msg, cv.w-2)
	if len(lines) > cv.h/3 {
		lines = lines[len(lines)-cv.h/3:]
	}
	st := stBar
	if a.msgErr {
		st = stError
	}
	base := cv.h - len(lines)
	if a.touch() {
		base -= keyRows // keep the bottom buttons usable
	}
	for i, l := range lines {
		cv.Fill(base+i, 0, cv.w, st)
		cv.Text(base+i, 1, st, l, 0)
	}
}
