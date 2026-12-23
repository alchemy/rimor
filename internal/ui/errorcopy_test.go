package ui

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"rimor.dev/internal/db"
)

// failedRunDriver runs a query that SQLite refuses.
func failedRunDriver(t *testing.T) *driver {
	t.Helper()
	path := filepath.Join(t.TempDir(), "e.db")
	c, err := sql.Open("sqlite", path)
	if err == nil {
		_, err = c.Exec(`CREATE TABLE t (id INTEGER)`)
		c.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	d := queryDriver(t, db.Config{Name: "e", Driver: db.SQLite, DSN: path}, 5*time.Second)
	t.Cleanup(d.m.explorer.Close)
	d.runSQL("SELECT * FROM no_such_table")
	if r := d.m.query.current().run; r == nil || r.err == nil {
		t.Fatalf("the query did not fail: %+v", r)
	}
	d.key("alt+3")
	return d
}

// clipboardOf runs a command and returns what it puts on the clipboard.
func clipboardOf(t *testing.T, cmd tea.Cmd) string {
	t.Helper()
	if cmd == nil {
		t.Fatal("no command")
	}
	var msgs []tea.Msg
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		msg := c()
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				walk(c)
			}
			return
		}
		msgs = append(msgs, msg)
	}
	walk(cmd)
	for _, msg := range msgs {
		if fmt.Sprintf("%T", msg) == "tea.setClipboardMsg" {
			return fmt.Sprint(msg)
		}
	}
	t.Fatalf("nothing copied: %#v", msgs)
	return ""
}

func TestErrorCopy(t *testing.T) {
	d := failedRunDriver(t)
	t.Run("y copies all of it", func(t *testing.T) {
		got := clipboardOf(t, d.m.results.Update(keyPress("y"), d.m.query.current()))
		if !strings.Contains(got, "no such table: no_such_table") {
			t.Fatalf("copied %q", got)
		}
		if !strings.Contains(d.m.results.Footer(d.m.query.current(), true), "error copied") {
			t.Fatal("no notice")
		}
	})
	t.Run("enter opens it to select from", func(t *testing.T) {
		d.key("enter")
		v, ok := d.m.modal.(*errorViewer)
		if !ok {
			t.Fatalf("modal = %T", d.m.modal)
		}
		if title, _ := d.m.hereScopes(); title != "Error" {
			t.Fatalf("help scope = %q", title)
		}
		// Select the first word and copy it.
		word, _, _ := strings.Cut(v.text, " ")
		for range len([]rune(word)) {
			d.send(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
		}
		if got := v.ed.SelectedText(); got != word {
			t.Fatalf("selected %q, want %q of %q", got, word, v.text)
		}
		_, cmd := v.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		if got := clipboardOf(t, cmd); got != word {
			t.Fatalf("ctrl+c copied %q", got)
		}
		d.key("esc")
		if d.m.modal != nil {
			t.Fatal("esc did not close it")
		}
	})
}

func TestErrorText(t *testing.T) {
	r := &run{
		query: "SELECT 1\nFROM nowhere",
		line:  4,
		err:   &db.Error{Message: `relation "nowhere" does not exist`, Code: "42P01", Hint: "Check the name.", Position: 15},
	}
	want := "relation \"nowhere\" does not exist\nCode: 42P01\nHint: Check the name.\nLine 6, column 6"
	if got := errorText(r); got != want {
		t.Fatalf("errorText =\n%s\nwant\n%s", got, want)
	}
}
