package main

import "testing"

// Labels must have the same width everywhere: symbols whose width differs
// between terminals shift the rest of the key bar.
func TestBarLabelsNarrow(t *testing.T) {
	for _, bar := range [][]keyButton{keyBar, termuxBar, termuxNoKbdBar} {
		for _, b := range bar {
			for _, r := range b.label {
				if width(string(r)) != 1 {
					t.Errorf("label %q: %q is %d columns wide", b.label, r, width(string(r)))
				}
			}
		}
	}
}
