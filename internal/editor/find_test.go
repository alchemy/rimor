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

func pat(t *testing.T, text string) *Pattern { t.Helper(); return compile(t, Query{Text: text}) }

func compile(t *testing.T, q Query) *Pattern {
	t.Helper()
	p, err := Compile(q)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFindIgnoresCaseAndWraps(t *testing.T) {
	m := findEditor("SELECT id\nFROM orders o\nJOIN order_lines l ON l.order_id = o.id")

	if !m.Find(pat(t, "ORDER"), true) {
		t.Fatal("no match for ORDER")
	}
	if l, c := m.CursorPosition(); l != 1 || c != 5 {
		t.Fatalf("first match at %d:%d, want 1:5", l, c)
	}
	if i, n := m.Matches(pat(t, "order")); i != 1 || n != 3 {
		t.Fatalf("Matches = %d of %d, want 1 of 3", i, n)
	}
	m.Find(pat(t, "order"), true)
	m.Find(pat(t, "order"), true)
	if i, _ := m.Matches(pat(t, "order")); i != 3 {
		t.Fatalf("after two more: match %d, want 3", i)
	}
	m.Find(pat(t, "order"), true) // wraps to the first
	if i, _ := m.Matches(pat(t, "order")); i != 1 {
		t.Fatalf("after wrapping: match %d, want 1", i)
	}
	m.Find(pat(t, "order"), false) // and back to the last
	if i, _ := m.Matches(pat(t, "order")); i != 3 {
		t.Fatalf("backwards from the first: match %d, want 3", i)
	}
	if m.Find(pat(t, "nowhere"), true) {
		t.Fatal("found text that is not there")
	}
}

// A found match is shown, not selected: the run key runs the selection,
// and must not run a fragment just because it was found.
func TestFoundMatchIsNotSelected(t *testing.T) {
	m := findEditor("DELETE FROM orders WHERE id = 1")
	m.Find(pat(t, "delete from orders"), true)
	if s := m.SelectedText(); s != "" {
		t.Fatalf("found match is selected: %q", s)
	}
	if i, n := m.Matches(pat(t, "delete from orders")); i != 1 || n != 1 {
		t.Fatalf("Matches = %d of %d, want 1 of 1", i, n)
	}
	press(m, "right") // moving off the match forgets it
	if i, _ := m.Matches(pat(t, "delete from orders")); i != 0 {
		t.Fatalf("after moving: match %d, want 0", i)
	}
}

func TestFindFromStartsWhereFindingBegan(t *testing.T) {
	m := findEditor("a x\nb x\nc x")
	m.SetCursorPosition(1, 0)
	if !m.FindFrom(pat(t, "x"), m.Mark()) {
		t.Fatal("no match")
	}
	if l, c := m.CursorPosition(); l != 1 || c != 2 {
		t.Fatalf("at %d:%d, want 1:2", l, c)
	}
	m.SetCursorPosition(2, 3)
	m.FindFrom(pat(t, "x"), m.Mark()) // past the last: wraps to the first
	if l, _ := m.CursorPosition(); l != 0 {
		t.Fatalf("at line %d, want 0", l)
	}
}

func TestHighlightMarksEveryMatch(t *testing.T) {
	m := findEditor("select 1;\nSELECT 2;")
	m.Highlight(pat(t, "select"))
	if got := m.marksFor(0); len(got) != 9 || !got[0] || !got[5] || got[6] {
		t.Fatalf("row 0 marks = %v", got)
	}
	if got := m.marksFor(1); !got[0] {
		t.Fatalf("row 1 marks = %v", got)
	}
	m.Highlight(nil)
	if got := m.marksFor(0); got != nil {
		t.Fatalf("marks after clearing: %v", got)
	}
	// The text is drawn unchanged.
	if v := ansi.Strip(m.View()); !strings.Contains(v, "SELECT 2;") {
		t.Fatalf("view lost text:\n%s", v)
	}
}

func TestFindOptions(t *testing.T) {
	const text = "id ID order_id città cittàx a.b axb"
	for _, c := range []struct {
		q    Query
		want int
	}{
		{Query{Text: "id"}, 3},
		{Query{Text: "id", Case: true}, 2},
		{Query{Text: "id", Word: true}, 2},
		{Query{Text: "id", Word: true, Case: true}, 1},
		{Query{Text: "città", Word: true}, 1},
		{Query{Text: "CITTÀ"}, 2},
		{Query{Text: "a.b"}, 1},
		{Query{Text: "a.b", Regex: true}, 2},
		{Query{Text: "^id", Regex: true}, 1},
		{Query{Text: "z*", Regex: true}, 0}, // only empty matches
	} {
		if _, n := findEditor(text).Matches(compile(t, c.q)); n != c.want {
			t.Errorf("%+v: %d matches, want %d", c.q, n, c.want)
		}
	}
	if _, err := Compile(Query{Text: "count(", Regex: true}); err == nil {
		t.Error("no error for a bad pattern")
	}
	// Columns count characters, not bytes.
	m := findEditor("è è x")
	m.Find(pat(t, "x"), true)
	if _, c := m.CursorPosition(); c != 4 {
		t.Errorf("column %d, want 4", c)
	}
}

// Finding from a selection that is a match goes on from it both ways.
func TestFindFromSelection(t *testing.T) {
	m := findEditor("x x x")
	m.SetCursorPosition(0, 2)
	press(m, "shift+right")
	p := pat(t, "x")
	if i, _ := m.Matches(p); i != 2 {
		t.Fatalf("selected match is %d, want 2", i)
	}
	k := m.Mark()
	m.Find(p, true)
	if i, _ := m.Matches(p); i != 3 {
		t.Errorf("next is %d, want 3", i)
	}
	m.Restore(k)
	if m.SelectedText() != "x" {
		t.Fatal("Restore lost the selection")
	}
	m.Find(p, false)
	if i, _ := m.Matches(p); i != 1 {
		t.Errorf("previous is %d, want 1", i)
	}
}

func TestReplace(t *testing.T) {
	m := findEditor("id, id, id")
	p := pat(t, "id")
	m.SetCursorPosition(0, 1)
	if m.Replace(p, "xid") || m.Text() != "id, id, id" {
		t.Fatalf("replaced a match not shown: %q", m.Text())
	}
	if !m.Replace(p, "xid") || m.Text() != "id, xid, id" {
		t.Fatalf("after one: %q", m.Text())
	}
	if _, c := m.CursorPosition(); c != 9 { // not the id inside xid
		t.Fatalf("went to column %d, want 9", c)
	}
	press(m, "ctrl+z")
	if m.Text() != "id, id, id" {
		t.Fatalf("after undo: %q", m.Text())
	}
}

func TestReplaceAll(t *testing.T) {
	m := findEditor("a b\nb b\nc")
	m.SetCursorPosition(2, 1)
	if n := m.ReplaceAll(pat(t, "b"), "$1"); n != 3 || m.Text() != "a $1\n$1 $1\nc" {
		t.Fatalf("%d: %q", n, m.Text())
	}
	if l, c := m.CursorPosition(); l != 2 || c != 1 {
		t.Errorf("cursor at %d:%d", l, c)
	}
	press(m, "ctrl+z")
	if m.Text() != "a b\nb b\nc" {
		t.Fatalf("one undo gave %q", m.Text())
	}
	press(m, "ctrl+y")
	if m.Text() != "a $1\n$1 $1\nc" {
		t.Fatalf("redo gave %q", m.Text())
	}
}

func TestReplaceGroups(t *testing.T) {
	for _, c := range []struct{ find, with, want string }{
		{`(\w+)_id`, "$1_key", "order_key = 7"}, // not a group called 1_key
		{`(?P<t>\w+)_id`, "${t}Id", "orderId = 7"},
		{`\d`, "[$&]", "order_id = [7]"},
		{`\d`, "$$1 $9 $x", "order_id = $1 $9 $x"},
		{` = `, `\n=\t`, "order_id\n=\t7"},
	} {
		m := findEditor("order_id = 7")
		m.ReplaceAll(compile(t, Query{Text: c.find, Regex: true}), c.with)
		if m.Text() != c.want {
			t.Errorf("%s → %s: %q, want %q", c.find, c.with, m.Text(), c.want)
		}
	}
}

// What covers the corner never hides the cursor or the match found.
func TestCover(t *testing.T) {
	long := strings.Repeat("-", 40) + "x"
	m := findEditor(long + "\nshort\n" + strings.Repeat("line\n", 30) + long)
	m.Focus()
	m.Cover(30, 3)
	p := pat(t, "x")
	for range 3 {
		m.Find(p, true)
		if x, y, ok := m.Cursor(); !ok || (y < 3 && x >= 30) {
			t.Fatalf("match at cell %d,%d (visible: %v), under the cover", x, y, ok)
		}
	}
	if rows := strings.Split(m.View(), "\n"); len(rows) != 10 {
		t.Fatalf("%d rows", len(rows))
	}
	m.SetCursorPosition(0, 40)
	m.Cover(0, 0)
	if _, y, _ := m.Cursor(); y != 0 {
		t.Errorf("uncovered: first line at row %d, want 0", y)
	}
}

func TestSingleLine(t *testing.T) {
	freshTerminal(t)
	m := findEditor("ab")
	m.SingleLine = true
	press(m, "end", "enter", "tab")
	m.Update(tea.PasteMsg{Content: " c\r\nd\n"})
	if m.Text() != "ab c d" {
		t.Fatalf("text %q", m.Text())
	}
	press(m, "ctrl+x")
	if m.Text() != "ab c d" {
		t.Fatal("ctrl+x without a selection cut the field")
	}
	// Cut here, paste in another editor of the program.
	press(m, "shift+home", "ctrl+x")
	other := findEditor("")
	press(other, "ctrl+v")
	other.Update(tea.ClipboardMsg{})
	if m.Text() != "" || other.Text() != "ab c d" {
		t.Fatalf("cut left %q, pasted %q", m.Text(), other.Text())
	}
}
