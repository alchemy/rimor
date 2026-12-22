package ui

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	mssql "github.com/microsoft/go-mssqldb"

	"rimor.dev/internal/config"
	"rimor.dev/internal/db"
)

func dacDriver(t *testing.T, target string) (*driver, db.Store) {
	t.Helper()
	store := db.Store{Path: filepath.Join(t.TempDir(), "c.json")}
	cfg, err := db.ParseTarget(target)
	if err != nil {
		t.Fatal(err)
	}
	settings := config.Defaults()
	settings.Icons = config.IconsPlain
	d := &driver{t: t, m: New(store, "", settings).WithTemporary(cfg), wait: 5 * time.Second}
	d.send(tea.WindowSizeMsg{Width: 160, Height: 30})
	t.Cleanup(d.m.explorer.Close)
	return d, store
}

func TestOneShotDACBehavior(t *testing.T) {
	d, store := dacDriver(t, "sqlserver://sa@sql.local?protocol=admin")

	root := d.m.explorer.roots[0]
	if !root.conn.cfg().DAC || !root.conn.temporary {
		t.Fatalf("root config: %+v", root.conn.cfg())
	}
	if root.loading || root.loaded || root.expandable() {
		t.Fatalf("DAC root should not load or expand in the explorer: loading=%v loaded=%v expandable=%v",
			root.loading, root.loaded, root.expandable())
	}
	if len(d.m.startup) != 1 {
		t.Fatalf("expected 1 startup connectDAC cmd, got %d", len(d.m.startup))
	}

	// Explorer and status bar mark it as DAC.
	screen := d.screen()
	if !strings.Contains(d.tree(), "DAC · mssql") {
		t.Errorf("tree lacks DAC tag:\n%s", d.tree())
	}
	if !strings.Contains(screen, "DAC") {
		t.Errorf("screen lacks DAC status:\n%s", screen)
	}

	// Pressing enter/l/r on the DAC root does not load catalog children.
	d.key("alt+1", "home", "down", "enter", "l", "r")
	if root.loading || root.loaded {
		t.Error("explorer attempted to expand a DAC connection")
	}

	// Pressing e on the DAC root does not open the connection form.
	d.key("e")
	if d.m.modal != nil {
		t.Errorf("editing a DAC root opened modal %T", d.m.modal)
	}
	if !strings.Contains(d.m.query.notice, "cannot be saved") {
		t.Errorf("unexpected notice on edit: %q", d.m.query.notice)
	}

	// Opening a new tab while DAC is selected does not attach a 2nd tab to DAC.
	d.key("ctrl+t")
	if len(d.m.query.tabs) != 2 {
		t.Fatalf("tabs = %d, want 2", len(d.m.query.tabs))
	}
	if d.m.query.current().ctx.conn != nil {
		t.Errorf("second tab attached to DAC connection: %+v", d.m.query.current().ctx)
	}

	// Picking the DAC connection in ctrl+e for the second tab is refused.
	d.key("ctrl+e")
	if p, ok := d.m.modal.(*contextPicker); !ok {
		t.Fatalf("expected contextPicker, got %T", d.m.modal)
	} else {
		p.refresh(&d.m.explorer)
	}
	d.send(contextChosenMsg{tab: d.m.query.current(), ctx: queryContext{conn: root.conn}})
	if d.m.query.current().ctx.conn != nil {
		t.Error("second tab was allowed to switch onto an in-use DAC connection")
	}
	if !strings.Contains(d.m.query.notice, "one tab at a time") {
		t.Errorf("expected single-tab notice, got %q", d.m.query.notice)
	}

	// Nothing was persisted.
	saved, _ := store.Load()
	if len(saved) != 0 {
		t.Errorf("DAC connection was saved: %+v", saved)
	}
}

func TestOneShotDACPasswordPrompt(t *testing.T) {
	d, store := dacDriver(t, "sqlserver://sa@127.0.0.1?protocol=admin")
	root := d.m.explorer.roots[0]
	tab := d.m.query.current()

	// Auth failure on connectDAC opens the password prompt.
	refused := mssql.Error{Number: 18456, Message: "Login failed for user 'sa'."}
	d.send(dacConnectedMsg{conn: root.conn, tab: tab, err: refused})
	if _, ok := d.m.modal.(*passwordPrompt); !ok {
		t.Fatalf("expected passwordPrompt, got %T:\n%s", d.m.modal, d.screen())
	}

	d.typeText("s3cret")
	next, cmd := d.m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	d.m = next.(Model)
	if cmd == nil {
		t.Fatal("enter did nothing")
	}
	// Apply the passwordChosenMsg (do not dial the network).
	next, retryCmd := d.m.Update(cmd())
	d.m = next.(Model)
	if retryCmd == nil {
		t.Fatal("expected connectDAC retry command")
	}
	if !strings.Contains(root.conn.cfg().DSN, "sa:s3cret@") || !root.conn.cfg().DAC {
		t.Errorf("unexpected DSN/DAC after password: %+v", root.conn.cfg())
	}

	// Non-auth errors (e.g. DAC already in use) do not ask for a password.
	d.send(dacConnectedMsg{conn: root.conn, tab: tab, err: mssql.Error{Number: 17810, Message: "Could not connect because the maximum number of '1' dedicated administrator connections already exists."}})
	if d.m.modal != nil {
		t.Errorf("non-auth DAC error opened modal %T", d.m.modal)
	}
	if !strings.Contains(d.m.query.notice, "DAC:") {
		t.Errorf("expected DAC error notice, got %q", d.m.query.notice)
	}
	if saved, _ := store.Load(); len(saved) != 0 {
		t.Errorf("saved: %+v", saved)
	}
}

func TestConnFormRejectsDAC(t *testing.T) {
	store := db.Store{Path: filepath.Join(t.TempDir(), "c.json")}
	d := &driver{t: t, m: New(store, "", config.Defaults())}
	d.send(tea.WindowSizeMsg{Width: 120, Height: 30})

	d.key("a")
	f, ok := d.m.modal.(*connForm)
	if !ok {
		t.Fatalf("expected connForm, got %T", d.m.modal)
	}
	f.name.SetValue("prod-dac")
	// Select SQL Server driver.
	for db.Drivers[f.driver] != db.SQLServer {
		f.driver = (f.driver + 1) % len(db.Drivers)
	}
	f.dsn.SetValue("sqlserver://sa@sql.local?protocol=admin")

	if cmd := f.submit(); cmd != nil {
		t.Error("connForm allowed saving a DAC connection")
	}
	if !strings.Contains(f.status, "-dac") {
		t.Errorf("unexpected validation status: %q", f.status)
	}
	if cmd := f.test(); cmd != nil {
		t.Error("connForm allowed testing a DAC connection")
	}
}

func TestAgentDACGuards(t *testing.T) {
	d, _ := dacDriver(t, "sqlserver://sa@127.0.0.1?protocol=admin")
	root := d.m.explorer.roots[0]
	connName := root.conn.cfg().Name

	call := func(tool string, args any) AgentReply {
		raw, _ := json.Marshal(args)
		reply := make(chan AgentReply, 1)
		cmd := d.m.agentRequest(AgentRequestMsg{Tool: tool, Args: raw, Reply: reply})
		if cmd != nil {
			cmd()
		}
		return <-reply
	}

	// list_connections marks dac: true and never queries ServerVersion.
	res := call("list_connections", map[string]any{})
	if res.Err != nil {
		t.Fatalf("list_connections: %v", res.Err)
	}
	b, _ := json.Marshal(res.Result)
	if !strings.Contains(string(b), `"dac":true`) {
		t.Errorf("list_connections missing dac:true: %s", b)
	}

	// Catalog tools fail fast with ErrDACUnsupported.
	for _, tool := range []string{"list_objects", "search_objects", "describe"} {
		r := call(tool, map[string]any{"connection": connName, "text": "x", "name": "t"})
		if !errors.Is(r.Err, db.ErrDACUnsupported) {
			t.Errorf("%s: got %v, want ErrDACUnsupported", tool, r.Err)
		}
	}

	// open_query replaces the untouched empty initial DAC tab.
	r := call("open_query", map[string]any{"connection": connName, "sql": "SELECT @@SPID"})
	if r.Err != nil {
		t.Fatalf("first open_query: %v", r.Err)
	}

	// A second open_query on the same DAC connection is refused.
	r = call("open_query", map[string]any{"connection": connName, "sql": "SELECT 1"})
	if r.Err == nil || !strings.Contains(r.Err.Error(), "Dedicated Administrator Connection") {
		t.Errorf("second open_query: got %v, want DAC single-tab error", r.Err)
	}
}
