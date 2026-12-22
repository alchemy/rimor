package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/microsoft/go-mssqldb/msdsn"
)

func TestIsDAC(t *testing.T) {
	yes := []string{
		"sqlserver://sa@sql.local?protocol=admin",
		"sqlserver://sa:pass@sql.local:1434?database=master&Protocol=ADMIN",
		"server=admin:sql.local;user id=sa",
		"Data Source=ADMIN:sql.local;User Id=sa;Database=erp",
		"server=sql.local;protocol=admin;user id=sa",
		"server=sql.local;Protocol=ADMIN",
		"odbc:server=sql.local;protocol=admin",
	}
	for _, dsn := range yes {
		if !IsDAC(SQLServer, dsn) {
			t.Errorf("IsDAC(SQLServer, %q) = false, want true", dsn)
		}
		if IsDAC(Postgres, dsn) {
			t.Errorf("IsDAC(Postgres, %q) = true, want false", dsn)
		}
	}

	no := []string{
		"",
		"sqlserver://sa@sql.local:1433?database=erp",
		"sqlserver://admin:secret@sql.local:1433?database=erp", // admin is the username
		"server=sql.local;user id=admin;password=secret",
		"server=tcp:sql.local;user id=sa",
	}
	for _, dsn := range no {
		if IsDAC(SQLServer, dsn) {
			t.Errorf("IsDAC(SQLServer, %q) = true, want false", dsn)
		}
	}
}

func TestWithDAC(t *testing.T) {
	cases := []struct {
		in       string
		wantPort uint64
		wantInst string
	}{
		{"sqlserver://sa@sql.local:1433?database=erp", 1434, ""},
		{"sqlserver://sa@sql.local?Protocol=tcp&database=erp", 1434, ""},
		{"sqlserver://sa@sql.local/SQLEXPRESS?database=erp", 0, "SQLEXPRESS"},
		{"server=sql.local;user id=sa;database=erp", 1434, ""},
		{"server=ADMIN:sql.local;user id=sa", 1434, ""},
		{"server=sql.local;protocol=tcp;database=erp", 1434, ""},
		{"odbc:server=sql.local;database=erp", 1434, ""},
	}
	for _, c := range cases {
		got, err := WithDAC(c.in)
		if err != nil {
			t.Fatalf("WithDAC(%q): %v", c.in, err)
		}
		if !IsDAC(SQLServer, got) {
			t.Errorf("WithDAC(%q) = %q: IsDAC is false", c.in, got)
		}
		p, err := msdsn.Parse(got)
		if err != nil {
			t.Fatalf("msdsn.Parse(%q) (from %q): %v", got, c.in, err)
		}
		if !slices.Contains(p.Protocols, "admin") {
			t.Errorf("WithDAC(%q) = %q: protocols = %v, want [admin]", c.in, got, p.Protocols)
		}
		if p.Port != c.wantPort || p.Instance != c.wantInst {
			t.Errorf("WithDAC(%q) = %q: port=%d inst=%q, want port=%d inst=%q", c.in, got, p.Port, p.Instance, c.wantPort, c.wantInst)
		}
	}
}

func TestParseTargetDAC(t *testing.T) {
	for _, c := range []struct {
		arg     string
		wantDAC bool
		name    string
	}{
		{"sqlserver://sa@sql.local?protocol=admin&database=Sales", true, "sql.local › Sales"},
		{"server=ADMIN:sql.local;user id=sa;database=erp", true, "sql.local › erp"},
		{"sqlserver://admin:secret@sql.local?database=Sales", false, "sql.local › Sales"},
	} {
		cfg, err := ParseTarget(c.arg)
		if err != nil {
			t.Fatalf("ParseTarget(%q): %v", c.arg, err)
		}
		if cfg.DAC != c.wantDAC || cfg.Name != c.name {
			t.Errorf("ParseTarget(%q): DAC=%v Name=%q, want DAC=%v Name=%q", c.arg, cfg.DAC, cfg.Name, c.wantDAC, c.name)
		}
		if c.wantDAC {
			p, err := msdsn.Parse(cfg.DSN)
			if err != nil || !slices.Contains(p.Protocols, "admin") {
				t.Errorf("ParseTarget(%q): normalized DSN %q protocols=%v err=%v", c.arg, cfg.DSN, p.Protocols, err)
			}
		}
	}
}

func TestDACPoolSingleSessionAndCatalogGuards(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "dac.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	raw.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY)")
	raw.Close()

	// Exercise the Pool's DAC guards using SQLite so no live SQL Server is required.
	p := NewPool(Config{Driver: SQLite, DSN: path, DAC: true})
	defer p.Close()

	if _, err := p.Children(ctx, nil); !errors.Is(err, ErrDACUnsupported) {
		t.Errorf("Children: got %v, want ErrDACUnsupported", err)
	}
	if _, err := p.Describe(ctx, "", "", "t"); !errors.Is(err, ErrDACUnsupported) {
		t.Errorf("Describe: got %v, want ErrDACUnsupported", err)
	}
	if _, err := p.Search(ctx, "", "t", 10); !errors.Is(err, ErrDACUnsupported) {
		t.Errorf("Search: got %v, want ErrDACUnsupported", err)
	}
	if _, err := p.ServerVersion(ctx); !errors.Is(err, ErrDACUnsupported) {
		t.Errorf("ServerVersion: got %v, want ErrDACUnsupported", err)
	}
	if _, err := p.Routine(ctx, Object{Kind: KindProcedure, Name: "p"}); !errors.Is(err, ErrDACUnsupported) {
		t.Errorf("Routine: got %v, want ErrDACUnsupported", err)
	}

	s1, err := p.Session(ctx, "")
	if err != nil {
		t.Fatalf("first Session: %v", err)
	}
	if !p.Connected() {
		t.Error("expected pool to report Connected while DAC session is open")
	}

	// A second concurrent session is refused immediately.
	if s2, err := p.Session(ctx, ""); !errors.Is(err, ErrDACInUse) {
		if s2 != nil {
			p.Release(s2)
		}
		t.Fatalf("second Session: got %v, want ErrDACInUse", err)
	}

	// Releasing frees the slot synchronously and drops the pool handle.
	p.Release(s1)
	if p.Connected() {
		t.Error("expected pool to report disconnected after DAC Release")
	}

	// A new session can now be opened.
	s3, err := p.Session(ctx, "")
	if err != nil {
		t.Fatalf("Session after Release: %v", err)
	}
	p.Close()
	if p.Connected() {
		t.Error("expected pool to report disconnected after Close")
	}
	if _, err := s3.ExecContext(ctx, "SELECT 1"); err == nil {
		t.Error("closed DAC session still executed a statement")
	}
}

func TestDACNotPersisted(t *testing.T) {
	store := Store{Path: filepath.Join(t.TempDir(), "connections.json")}
	if err := store.Save([]Config{{Name: "a", Driver: SQLServer, DSN: "sqlserver://sa@host", DAC: true}}); err != nil {
		t.Fatal(err)
	}
	got, err := store.Load()
	if err != nil || len(got) != 1 {
		t.Fatalf("Load: %+v, %v", got, err)
	}
	if got[0].DAC {
		t.Error("DAC was persisted to connections.json")
	}
}
