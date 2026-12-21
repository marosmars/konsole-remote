package main

import "testing"

func styleAt(l sline, i int) string { return l.st[i] }

func TestHighlightClaude(t *testing.T) {
	lines := []string{
		"❯ fix the bug",              // 0 user turn
		"",                           // 1
		"● Now wire it in.",          // 2 prose
		"● Bash(go test ./...)",      // 3 tool call
		"  ⎿  ok  pkg 0.1s",          // 4 result
		"      12 + added line",      // 5 diff add
		"  Read 1 file, ran 2 shell", // 6 summary
		"1. a numbered prose item",   // 7 not a menu
		" Do you want to proceed?",   // 8 question
		" ❯ 1. Yes",                  // 9 chosen option
		"   2. No",                   // 10 option
		"✻ Thinking… (3s)",           // 11 spinner
		"──────────",                 // 12 rule
		"❯ typed",                    // 13 input box
		"──────────",                 // 14 rule
		"  status line",              // 15 status
	}
	out := highlight(lines, true)
	cases := []struct {
		line, rune int
		want       string
	}{
		{0, 2, hlUser}, {2, 2, hlText}, {3, 2, hlTool}, {3, 6, hlToolArg},
		{4, 7, hlDim}, {5, 8, hlAdd}, {6, 3, hlSummary}, {7, 5, hlText},
		{8, 2, hlAsk}, {9, 4, hlChosen}, {10, 4, hlOption}, {11, 3, hlSpin},
		{12, 0, hlFaint}, {13, 0, hlPrompt}, {13, 3, hlInput}, {15, 3, hlDim},
	}
	for _, c := range cases {
		if got := styleAt(out[c.line], c.rune); got != c.want {
			t.Errorf("line %d %q rune %d: got %q want %q", c.line, lines[c.line], c.rune, got, c.want)
		}
	}
}

func TestHighlightShell(t *testing.T) {
	l := highlightShell("user@host:~/src$ ls")
	if l.st[0] != hlPUser || l.st[11] != hlPPath || l.st[17] != hlText {
		t.Errorf("prompt styles: %q %q %q", l.st[0], l.st[15], l.st[21])
	}
	if e := highlightShell("go: error loading module"); e.st[0] != hlErr {
		t.Errorf("error line not red")
	}
}

func TestWrapStyledHang(t *testing.T) {
	rows := wrapStyled(newSline("● alpha beta gamma delta", hlText), 12)
	if len(rows) < 2 || rows[1].pad != 2 {
		t.Errorf("want hanging indent 2, got %+v", rows)
	}
}
