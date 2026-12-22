package main

import (
	"strings"
	"testing"

	"rimor.dev/internal/db"
)

func TestParseTargetArgsDAC(t *testing.T) {
	cfg, err := parseTargetArgs([]string{"sqlserver://sa@sql.local?database=master"}, true, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg == nil || cfg.Driver != db.SQLServer || !cfg.DAC || !cfg.ReadOnly {
		t.Fatalf("got %+v", cfg)
	}
	if !db.IsDAC(cfg.Driver, cfg.DSN) {
		t.Errorf("DSN does not enable DAC: %q", cfg.DSN)
	}

	// Auto-detected from DSN without -dac flag.
	cfg, err = parseTargetArgs([]string{"server=ADMIN:sql.local;user id=sa"}, false, false)
	if err != nil || cfg == nil || !cfg.DAC {
		t.Fatalf("auto-detect DAC: %+v, %v", cfg, err)
	}

	// -dac without target or on non-SQL Server fails.
	if _, err := parseTargetArgs(nil, false, true); err == nil || !strings.Contains(err.Error(), "-dac") {
		t.Errorf("expected error for bare -dac, got %v", err)
	}
	if _, err := parseTargetArgs([]string{"postgres://me@host/db"}, false, true); err == nil || !strings.Contains(err.Error(), "SQL Server") {
		t.Errorf("expected SQL Server error for postgres + -dac, got %v", err)
	}
}
