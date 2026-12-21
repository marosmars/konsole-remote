package main

// Colours for plain screen text. Konsole's D-Bus API gives text only, so the
// colours are guessed from the text: shell prompts and errors in any tab, and
// the structure of Claude Code (user turns, tool calls, results, diffs,
// spinner, input box, menus) in tabs that run claude.

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// sline is one screen line with a style for every rune.
type sline struct {
	r  []rune
	st []string
}

const (
	hlText    = "\x1b[0;38;5;252m"
	hlDim     = "\x1b[0;38;5;244m"
	hlFaint   = "\x1b[0;38;5;240m"
	hlUser    = "\x1b[0;1;38;5;231;48;5;238m"
	hlPrompt  = "\x1b[0;1;38;5;39m"
	hlUserMk  = "\x1b[0;1;38;5;39;48;5;238m"
	hlBullet  = "\x1b[0;1;38;5;41m"
	hlTool    = "\x1b[0;1;38;5;231m"
	hlToolArg = "\x1b[0;38;5;117m"
	hlAdd     = "\x1b[0;38;5;157;48;5;22m"
	hlDel     = "\x1b[0;38;5;224;48;5;52m"
	hlSpin    = "\x1b[0;38;5;209m"
	hlSpinB   = "\x1b[0;1;38;5;209m"
	hlInput   = "\x1b[0;1;38;5;231m"
	hlOption  = "\x1b[0;38;5;117m"
	hlChosen  = "\x1b[0;1;38;5;16;48;5;117m"
	hlAsk     = "\x1b[0;1;38;5;221m"
	hlErr     = "\x1b[0;38;5;210m"
	hlWarn    = "\x1b[0;38;5;221m"
	hlPUser   = "\x1b[0;1;38;5;114m"
	hlPPath   = "\x1b[0;1;38;5;75m"
	hlHead    = "\x1b[0;1;38;5;231m"
	hlSummary = "\x1b[0;38;5;117m"
	hlCode    = "\x1b[0;38;5;180m"
)

var (
	reShellPrompt = regexp.MustCompile(`^([\w.-]+@[\w.-]+)(:)([^$#]*)([$#]) ?`)
	reErr         = regexp.MustCompile(`(?i)\b(error|fatal|fail|failed|failure|panic|traceback|denied)\b`)
	reWarn        = regexp.MustCompile(`(?i)\bwarn(ing)?\b`)
	reTool        = regexp.MustCompile(`^● ([A-Z][\w]*)\(`)
	reSummary     = regexp.MustCompile(`^\s{1,3}(Read|Ran|Running|Reading|Searched|Searching|Wrote|Writing|Edited|Editing|Updated|Updating|Fetched|Fetching|Listed|Called|Calling) `)
	reDiff        = regexp.MustCompile(`^\s*(?:⎿\s+)?\d+\s{1,2}([-+])`)
	reSpinner     = regexp.MustCompile(`^[·✢✳✶✻✽*] \S.*(…|\(\d+[sm]|for \d)`)
	reOption      = regexp.MustCompile(`^(\s*)(❯\s*)?(\d+\.\s.*)$`)
	reChosen      = regexp.MustCompile(`^\s*❯\s*\d+\.\s`)
	reAsk         = regexp.MustCompile(`^\s*(Do you want|Would you like|Allow )`)
	reHeading     = regexp.MustCompile(`^\s*(#{1,4} )`)
	reBullet      = regexp.MustCompile(`^(\s*)([-*•] |\d+\. )`)
	reTableBorder = regexp.MustCompile(`^[\s│┃|]*[┌└├╭╰─┬┴┼┐┘┤╮╯]`)
)

func newSline(s string, st string) sline {
	r := []rune(s)
	l := sline{r: r, st: make([]string, len(r))}
	for i := range l.st {
		l.st[i] = st
	}
	return l
}

// paint styles the runes of l that match byte range [b0, b1) of s.
func (l sline) paint(s string, b0, b1 int, st string) {
	r0 := utf8.RuneCountInString(s[:b0])
	r1 := r0 + utf8.RuneCountInString(s[b0:b1])
	for i := r0; i < r1 && i < len(l.st); i++ {
		l.st[i] = st
	}
}

func (l sline) paintAll(st string) {
	for i := range l.st {
		l.st[i] = st
	}
}

// highlight styles every line of a screen.
func highlight(lines []string, claude bool) []sline {
	if claude {
		return highlightClaude(lines)
	}
	out := make([]sline, len(lines))
	for i, s := range lines {
		out[i] = highlightShell(s)
	}
	return out
}

func highlightShell(s string) sline {
	l := newSline(s, hlText)
	if m := reShellPrompt.FindStringSubmatchIndex(s); m != nil {
		l.paint(s, m[2], m[3], hlPUser)
		l.paint(s, m[4], m[5], hlDim)
		l.paint(s, m[6], m[7], hlPPath)
		l.paint(s, m[8], m[9], hlDim)
		return l
	}
	if reErr.MatchString(s) {
		l.paintAll(hlErr)
	} else if reWarn.MatchString(s) {
		l.paintAll(hlWarn)
	}
	return l
}

// claude block kinds, carried from line to line
const (
	blkNone = iota
	blkUser
	blkText
	blkResult
)

func highlightClaude(lines []string) []sline {
	out := make([]sline, len(lines))

	// The input box is the last pair of rules; below it is the status area.
	lastRule, prevRule := -1, -1
	for i := len(lines) - 1; i >= 0; i-- {
		if isRule(lines[i]) && strings.Contains(lines[i], "──") {
			if lastRule < 0 {
				lastRule = i
			} else {
				prevRule = i
				break
			}
		}
	}

	// Menus: numbered options near a question or a ❯-selected option.
	inMenu := make([]bool, len(lines))
	for i, s := range lines {
		if !reAsk.MatchString(s) && !reChosen.MatchString(s) {
			continue
		}
		// mark the run of option lines next to it (blank lines allowed)
		inMenu[i] = true
		for j := i - 1; reChosen.MatchString(s) && j >= 0 && reOption.MatchString(lines[j]); j-- {
			inMenu[j] = true
		}
		for j := i + 1; j < len(lines) && j <= i+8; j++ {
			if lines[j] != "" && !reOption.MatchString(lines[j]) {
				break
			}
			inMenu[j] = true
		}
	}

	blk := blkNone
	for i, s := range lines {
		l := newSline(s, hlText)
		out[i] = l
		trim := strings.TrimLeft(s, " ")
		indent := len(s) - len(trim)

		switch {
		case prevRule >= 0 && i > prevRule && i < lastRule:
			// input box
			l.paintAll(hlInput)
			if strings.HasPrefix(trim, "❯") || strings.HasPrefix(trim, ">") {
				l.paint(s, indent, indent+len(string([]rune(trim)[:1])), hlPrompt)
			}
			continue
		case lastRule >= 0 && i > lastRule:
			l.paintAll(hlDim) // status line, mode, hints
			continue
		case isRule(s):
			l.paintAll(hlFaint)
			blk = blkNone
			continue
		case s == "":
			if blk == blkUser {
				blk = blkNone
			}
			continue
		}

		// lines that start a block
		switch {
		case indent == 0 && (strings.HasPrefix(s, "❯ ") || strings.HasPrefix(s, "> ")):
			blk = blkUser
		case strings.HasPrefix(s, "● "):
			blk = blkText
			l.paint(s, 0, len("●"), hlBullet)
			if m := reTool.FindStringSubmatchIndex(s); m != nil {
				l.paint(s, m[2], m[3], hlTool)
				l.paint(s, m[3], len(s), hlToolArg)
			}
			continue
		case strings.HasPrefix(trim, "⎿"):
			blk = blkResult
		case reSummary.MatchString(s):
			blk = blkResult
			l.paintAll(hlSummary)
			continue
		case indent == 0 && reSpinner.MatchString(s):
			blk = blkNone
			l.paintAll(hlSpin)
			l.paint(s, 0, len(string([]rune(s)[:1])), hlSpinB)
			continue
		case indent == 0:
			// any other text at column 0 ends a user or result block
			if blk == blkUser || blk == blkResult {
				blk = blkText
			}
		}

		switch blk {
		case blkUser:
			l.paintAll(hlUser)
			if strings.HasPrefix(s, "❯") || strings.HasPrefix(s, ">") {
				l.paint(s, 0, len(string([]rune(s)[:1])), hlUserMk)
			}
			continue
		case blkResult:
			if m := reDiff.FindStringSubmatchIndex(s); m != nil {
				if s[m[2]] == '+' {
					l.paintAll(hlAdd)
				} else {
					l.paintAll(hlDel)
				}
				continue
			}
			l.paintAll(hlDim)
			if reErr.MatchString(s) {
				l.paintAll(hlErr)
			}
			if j := strings.Index(s, "⎿"); j >= 0 {
				l.paint(s, j, j+len("⎿"), hlFaint)
			}
			continue
		}

		// assistant text, menus and questions
		switch {
		case reAsk.MatchString(s):
			l.paintAll(hlAsk)
		case inMenu[i] && reOption.MatchString(s):
			m := reOption.FindStringSubmatchIndex(s)
			if m[4] >= 0 {
				l.paint(s, m[4], len(s), hlChosen)
			} else {
				l.paint(s, m[6], len(s), hlOption)
			}
		case reTableBorder.MatchString(s):
			l.paintAll(hlFaint)
		default:
			if m := reHeading.FindStringIndex(s); m != nil {
				l.paintAll(hlHead)
			} else if m := reBullet.FindStringSubmatchIndex(s); m != nil {
				l.paint(s, m[4], m[5], hlBullet)
			}
			paintPipes(l)
			paintBackticks(l)
		}
	}
	return out
}

// paintPipes dims the cell borders of tables.
func paintPipes(l sline) {
	for i, r := range l.r {
		if r == '│' || r == '┃' {
			l.st[i] = hlFaint
		}
	}
}

// paintBackticks colours `code` spans that survived rendering.
func paintBackticks(l sline) {
	open := -1
	for i, r := range l.r {
		if r != '`' {
			continue
		}
		if open < 0 {
			open = i
			continue
		}
		for j := open; j <= i; j++ {
			l.st[j] = hlCode
		}
		open = -1
	}
}

// hangIndent is where continuation rows of a wrapped line start: under the
// text after the line's indent and its marker (●, ⎿, ❯, a bullet).
func hangIndent(r []rune, w int) int {
	i := 0
	for i < len(r) && r[i] == ' ' {
		i++
	}
	if i < len(r) {
		switch r[i] {
		case '●', '⎿', '❯', '>', '-', '*', '•':
			if i+1 < len(r) && r[i+1] == ' ' {
				i += 2
				for i < len(r) && r[i] == ' ' {
					i++
				}
			}
		}
	}
	return min(i, w/3)
}
