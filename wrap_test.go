package main

import (
	"reflect"
	"testing"
)

func TestWrap(t *testing.T) {
	cases := []struct {
		in   string
		w    int
		want []string
	}{
		{"short", 10, []string{"short"}},
		{"hello world again", 11, []string{"hello world", "again"}},
		{"abcdefghijkl", 5, []string{"abcde", "fghij", "kl"}},
		{"──────────", 4, []string{"────"}},
		{"日本語テキスト", 6, []string{"日本語", "テキス", "ト"}},
	}
	for _, c := range cases {
		if got := wrap(c.in, c.w); !reflect.DeepEqual(got, c.want) {
			t.Errorf("wrap(%q, %d) = %q, want %q", c.in, c.w, got, c.want)
		}
	}
}

func TestNextEvent(t *testing.T) {
	cases := []struct {
		in  string
		key string
		btn int
	}{
		{"\x1b[[A", "f1", -1}, {"\x1bOP", "f1", -1}, {"\x1b[A", "up", -1},
		{"\x1b[Ma>3", "", 65}, {"\x1b[<0;5;7M", "", 0}, {"\r", "enter", -1},
	}
	for _, c := range cases {
		ev, n, ok := nextEvent([]byte(c.in), false)
		if !ok || n != len(c.in) || ev.Key != c.key {
			t.Errorf("%q: key %q n %d ok %v", c.in, ev.Key, n, ok)
		}
		if c.btn >= 0 && (ev.Mouse == nil || ev.Mouse.Button != c.btn) {
			t.Errorf("%q: mouse %+v", c.in, ev.Mouse)
		}
	}
}
