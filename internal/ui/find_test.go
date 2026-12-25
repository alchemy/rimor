package ui

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"rimor.dev/internal/db"
)

func findDriver(t *testing.T, text string) *driver {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shop.db")
	c, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(`CREATE TABLE orders (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	c.Close()
	d := queryDriver(t, db.Config{Name: "shop", Driver: db.SQLite, DSN: path}, 5*time.Second)
	t.Cleanup(d.m.explorer.Close)
	d.key("alt+2")
	d.send(tea.PasteMsg{Content: text})
	d.key("ctrl+home")
	return d
}

// findState is what the box says: the text and the count.
func (d *driver) findState() string {
	d.t.Helper()
	f := d.m.query.find
	if f == nil {
		d.t.Fatal("the find box is not open")
	}
	return f.text.Text() + " | " + ansi.Strip(f.count())
}

func (d *driver) wantFind(want string) {
	d.t.Helper()
	if got := d.findState(); got != want {
		d.t.Fatalf("find box = %q, want %q", got, want)
	}
}

func (d *driver) wantQuery(want string) {
	d.t.Helper()
	if got := d.m.query.current().ed.Text(); got != want {
		d.t.Fatalf("query = %q, want %q", got, want)
	}
}

func TestFindBox(t *testing.T) {
	d := findDriver(t, "SELECT id FROM orders;\n-- the orders table\nSELECT count(*) FROM Orders;")
	ed := d.m.query.current().ed

	d.key("ctrl+f")
	d.wantFind(" | ")
	d.typeText("ORDERS")
	d.wantFind("ORDERS | 1 of 3")
	d.key("enter")
	if l, c := ed.CursorPosition(); l != 1 || c != 7 {
		t.Fatalf("enter went to %d:%d, want 1:7", l, c)
	}
	d.key("up")
	d.wantFind("ORDERS | 1 of 3")

	// The box is in the pane's top right corner.
	s := d.screen()
	t.Log("\n" + s)
	rows := strings.Split(s, "\n")
	if !strings.HasSuffix(rows[1], "1 of 3 ─╮│") || !strings.Contains(rows[2], "│ ORDERS") || !strings.HasSuffix(rows[2], "││") {
		t.Fatalf("the box is not in the corner:\n%s", s)
	}

	d.key("esc")
	if d.m.query.find != nil {
		t.Fatal("esc did not close the box")
	}

	// F3 finds the last text again with the box closed.
	d.key("ctrl+home", "f3")
	if l, c := ed.CursorPosition(); l != 0 || c != 15 {
		t.Fatalf("F3 went to %d:%d, want 0:15", l, c)
	}
	if n := ansi.Strip(d.m.query.notice); n != `"ORDERS": 1 of 3` {
		t.Fatalf("notice = %q", n)
	}
	d.key("shift+f3")
	if l, _ := ed.CursorPosition(); l != 2 {
		t.Fatalf("shift+F3 went to line %d, want 2", l)
	}

	// ctrl+f again offers the last text; typing replaces it.
	d.key("ctrl+f")
	d.wantFind("ORDERS | 3 of 3")
	d.typeText("z z")
	d.wantFind("z z | no match")
}

// Editing keys act on the field alone while the box has the focus.
func TestFindBoxEditing(t *testing.T) {
	const query = "SELECT count(*) FROM orders;"
	d := findDriver(t, query)
	d.key("ctrl+f")
	d.typeText("from orders")
	d.key("ctrl+a", "ctrl+x")
	d.wantFind(" | ")
	d.key("ctrl+v")
	d.wantFind("from orders | 1 of 1")
	d.key("ctrl+shift+left", "ctrl+c", "home", "ctrl+v")
	d.wantFind("ordersfrom orders | no match")
	d.key("ctrl+z")
	d.wantFind("from orders | 1 of 1")
	d.key("end", "ctrl+backspace", "backspace", "left", "delete")
	d.wantFind("fro | 1 of 1")
	d.send(tea.PasteMsg{Content: "m"})
	d.wantFind("from | 1 of 1")
	d.key("ctrl+u")
	d.wantFind(" | ")
	d.wantQuery(query)

	// What was copied in the box pastes into the query.
	d.key("ctrl+f", "ctrl+end", "ctrl+v")
	d.wantQuery(query + "orders")
	d.wantFind(" | ")
}

// The focus moves to the query and back with the box open.
func TestFindBoxFocus(t *testing.T) {
	d := findDriver(t, "a b a")
	d.key("ctrl+f")
	d.typeText("a")
	d.key("ctrl+f", "end")
	d.typeText("a")
	d.wantQuery("a b aa")
	d.wantFind("a | 3 matches")
	d.key("ctrl+a", "ctrl+f") // a one-line selection is what to find
	d.wantFind("a b aa | 1 of 1")

	// Clicks: outside the box, then on its field.
	left, _, _ := d.m.layout()
	click := func(x, y int) { d.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}) }
	click(left+3, 5)
	if d.m.query.inFindBox() {
		t.Fatal("a click in the query left the focus in the box")
	}
	b := d.m.query.findBox()
	click(left+1+b.fieldX+1, 2)
	d.typeText("X")
	d.wantFind("aX b aa | no match")
	d.wantQuery("a b aa")

	d.key("ctrl+f", "esc") // esc closes it from the query too
	if d.m.query.find != nil {
		t.Fatal("esc in the query left the box open")
	}
}

// Commands act on the tab and leave the box open. Run runs the query's
// selection, or all of it: never what is selected in the box, or found.
func TestFindBoxCommands(t *testing.T) {
	d := findDriver(t, "SELECT id FROM orders;\nSELECT 2;")
	ran := func(want string) {
		t.Helper()
		if r := d.m.query.current().run; r == nil || r.query != want {
			t.Fatalf("ran %+v, want %q", r, want)
		}
	}
	d.key("ctrl+f")
	d.typeText("select")
	d.key("ctrl+a", "f5")
	ran("SELECT id FROM orders;\nSELECT 2;")
	d.wantFind("select | 1 of 2")
	d.key("esc", "ctrl+end", "shift+home", "ctrl+f", "f5")
	ran("SELECT 2;")
	d.typeText("nowhere") // no match: the selection is as it was
	d.key("f5")
	ran("SELECT 2;")

	d.key("ctrl+t")
	if d.m.query.find != nil {
		t.Fatal("the box followed to another tab")
	}
}

func TestFindBoxOptions(t *testing.T) {
	d := findDriver(t, "id ID order_id")
	d.key("ctrl+f")
	d.typeText("id")
	d.wantFind("id | 1 of 3")
	d.key("alt+c")
	d.wantFind("id | 1 of 2")
	d.key("alt+w")
	d.wantFind("id | 1 of 1")
	d.key("alt+c", "alt+w", "alt+r", "ctrl+u")
	d.typeText("i(d")
	d.wantFind("i(d | bad pattern")
	if s := d.screen(); !strings.Contains(s, "missing closing )") {
		t.Errorf("the reason is not shown:\n%s", s)
	}
	d.typeText(")$")
	d.wantFind("i(d)$ | 1 of 1")
}

func TestFindBoxReplace(t *testing.T) {
	d := findDriver(t, "id, id, id")
	d.key("ctrl+f")
	d.typeText("id")
	d.key("tab")
	d.typeText("key")
	t.Log("\n" + d.screen())
	d.wantQuery("id, id, id")
	d.key("enter")
	d.wantQuery("key, id, id")
	d.wantFind("id | 1 of 2")
	d.key("ctrl+r")
	d.wantQuery("key, key, key")
	if n := ansi.Strip(d.m.query.notice); n != "✓ 2 matches replaced" {
		t.Errorf("notice = %q", n)
	}
	d.key("ctrl+f", "ctrl+z") // undone in the query, in one step
	d.wantQuery("key, id, id")
}

// The box fits every pane, down to the lowest, and never hides the match.
func TestFindBoxSizes(t *testing.T) {
	d := findDriver(t, strings.Repeat("-", 90)+"x\nb")
	d.key("ctrl+f")
	d.typeText("x")
	d.key("tab")
	for _, size := range [][2]int{{160, 50}, {120, 24}, {120, 16}, {80, 14}, {60, 12}, {50, 40}} {
		d.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		s := d.screen()
		if strings.Contains(s, "too small") {
			continue
		}
		q := &d.m.query
		b := q.findBox()
		if b.width > q.width || b.height > q.height {
			t.Errorf("%v: box %+v in a %d×%d pane", size, b, q.width, q.height)
		}
		if x, y, ok := q.current().ed.Cursor(); !ok || (b.height < q.height && y < b.height && x >= b.x) {
			t.Errorf("%v: match at %d,%d (visible: %v) under box %+v\n%s", size, x, y, ok, b, s)
		}
		if x, y, ok := q.Cursor(); !ok || x >= q.width || y >= q.height {
			t.Errorf("%v: cursor at %d,%d", size, x, y)
		}
		t.Logf("%v\n%s", size, s)
	}
}
