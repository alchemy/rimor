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

func (d *driver) findBar() string {
	if d.m.query.find == nil {
		return ""
	}
	return strings.TrimRight(ansi.Strip(d.m.query.findBar()), " ")
}

func TestFindBar(t *testing.T) {
	d := findDriver(t, "SELECT id FROM orders;\n-- the orders table\nSELECT count(*) FROM Orders;")
	ed := d.m.query.current().ed

	d.key("ctrl+f")
	if bar := d.findBar(); !strings.Contains(bar, "type to find") {
		t.Fatalf("empty bar = %q", bar)
	}
	d.typeText("ORDERS")
	if bar := d.findBar(); !strings.HasSuffix(bar, "ORDERS  1 of 3") {
		t.Fatalf("bar = %q", bar)
	}
	d.key("enter")
	if l, c := ed.CursorPosition(); l != 1 || c != 7 {
		t.Fatalf("enter went to %d:%d, want 1:7", l, c)
	}
	d.key("up")
	if bar := d.findBar(); !strings.HasSuffix(bar, "1 of 3") {
		t.Fatalf("after up: bar = %q", bar)
	}
	if !strings.Contains(ansi.Strip(d.m.render()), " find ORDERS") {
		t.Fatal("the bar is not on screen")
	}

	d.key("esc")
	if d.m.query.find != nil {
		t.Fatal("esc did not close the bar")
	}
	// The whole tab runs, not the match.
	d.key("ctrl+enter")
	if r := d.m.query.current().run; r == nil || !strings.Contains(r.query, "count(*)") {
		t.Fatalf("ran %+v, want the whole tab", r)
	}

	// F3 finds the last text again with the bar closed.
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
	if bar := d.findBar(); !strings.Contains(bar, "ORDERS") {
		t.Fatalf("reopened bar = %q", bar)
	}
	d.typeText("zzz")
	if bar := d.findBar(); !strings.HasSuffix(bar, "zzz  no match") {
		t.Fatalf("bar = %q", bar)
	}
	// A key the bar does not take closes it and acts as usual.
	d.key("ctrl+w")
	if d.m.query.find != nil {
		t.Fatal("ctrl+w left the bar open")
	}
}

// ctrl+v in the bar pastes into the bar, not into the query. With no
// answer from the terminal it is what rimor copied last.
func TestFindBarPaste(t *testing.T) {
	d := findDriver(t, "SELECT count(*) FROM orders;")
	ed := d.m.query.current().ed
	d.key("ctrl+c") // no selection: copies the line
	d.key("ctrl+f", "ctrl+v")
	if d.m.query.find == nil {
		t.Fatal("ctrl+v closed the bar")
	}
	if got := d.m.query.find.text; got != "SELECT count(*) FROM orders;" {
		t.Fatalf("bar text = %q", got)
	}
	if ed.Text() != "SELECT count(*) FROM orders;" {
		t.Fatalf("the query changed: %q", ed.Text())
	}
}
