package editor

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func findEditor(text string) *Model {
	m := New(Theme{})
	m.SetSize(60, 10)
	m.SetText(text)
	return m
}

func TestFindIgnoresCaseAndWraps(t *testing.T) {
	m := findEditor("SELECT id\nFROM orders o\nJOIN order_lines l ON l.order_id = o.id")

	if !m.Find("ORDER", true) {
		t.Fatal("no match for ORDER")
	}
	if l, c := m.CursorPosition(); l != 1 || c != 5 {
		t.Fatalf("first match at %d:%d, want 1:5", l, c)
	}
	if i, n := m.Matches("order"); i != 1 || n != 3 {
		t.Fatalf("Matches = %d of %d, want 1 of 3", i, n)
	}
	m.Find("order", true)
	m.Find("order", true)
	if i, _ := m.Matches("order"); i != 3 {
		t.Fatalf("after two more: match %d, want 3", i)
	}
	m.Find("order", true) // wraps to the first
	if i, _ := m.Matches("order"); i != 1 {
		t.Fatalf("after wrapping: match %d, want 1", i)
	}
	m.Find("order", false) // and back to the last
	if i, _ := m.Matches("order"); i != 3 {
		t.Fatalf("backwards from the first: match %d, want 3", i)
	}
	if m.Find("nowhere", true) {
		t.Fatal("found text that is not there")
	}
}

// A found match is shown, not selected: the run key runs the selection,
// and must not run a fragment just because it was found.
func TestFoundMatchIsNotSelected(t *testing.T) {
	m := findEditor("DELETE FROM orders WHERE id = 1")
	m.Find("delete from orders", true)
	if s := m.SelectedText(); s != "" {
		t.Fatalf("found match is selected: %q", s)
	}
	if i, n := m.Matches("delete from orders"); i != 1 || n != 1 {
		t.Fatalf("Matches = %d of %d, want 1 of 1", i, n)
	}
	press(m, "right") // moving off the match forgets it
	if i, _ := m.Matches("delete from orders"); i != 0 {
		t.Fatalf("after moving: match %d, want 0", i)
	}
}

func TestFindFromStartsWhereFindingBegan(t *testing.T) {
	m := findEditor("a x\nb x\nc x")
	if !m.FindFrom("x", 1, 0) {
		t.Fatal("no match")
	}
	if l, c := m.CursorPosition(); l != 1 || c != 2 {
		t.Fatalf("at %d:%d, want 1:2", l, c)
	}
	m.FindFrom("x", 2, 3) // past the last: wraps to the first
	if l, _ := m.CursorPosition(); l != 0 {
		t.Fatalf("at line %d, want 0", l)
	}
}

func TestHighlightMarksEveryMatch(t *testing.T) {
	m := findEditor("select 1;\nSELECT 2;")
	m.Highlight("select")
	if got := m.marksFor(0); len(got) != 9 || !got[0] || !got[5] || got[6] {
		t.Fatalf("row 0 marks = %v", got)
	}
	if got := m.marksFor(1); !got[0] {
		t.Fatalf("row 1 marks = %v", got)
	}
	m.Highlight("")
	if got := m.marksFor(0); got != nil {
		t.Fatalf("marks after clearing: %v", got)
	}
	// The text is drawn unchanged.
	if v := ansi.Strip(m.View()); !strings.Contains(v, "SELECT 2;") {
		t.Fatalf("view lost text:\n%s", v)
	}
}

// PasteTo reads the clipboard as ctrl+v does but hands the text over,
// leaving the buffer alone.
func TestPasteToGivesTheClipboardAway(t *testing.T) {
	freshTerminal(t)
	m := findEditor("SELECT 1")
	var got string
	m.PasteTo(func(s string) { got = s })
	m.Update(tea.ClipboardMsg{Content: "orders"})
	if got != "orders" {
		t.Fatalf("callback got %q, want %q", got, "orders")
	}
	if m.Text() != "SELECT 1" {
		t.Fatalf("buffer changed: %q", m.Text())
	}
	// The next ctrl+v pastes into the buffer again.
	press(m, "ctrl+end", "ctrl+v")
	m.Update(tea.ClipboardMsg{Content: "0"})
	if m.Text() != "SELECT 10" {
		t.Fatalf("after ctrl+v: %q", m.Text())
	}
}
