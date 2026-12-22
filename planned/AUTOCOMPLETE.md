# Autocomplete in the editor

Status: planned, not started.

The editor offers names as you type: keywords, schemas, tables, views,
columns and functions. tabletist has this; rimor has highlighting but no
completion today.

## What is offered, where

The cursor's place in the statement decides the list:

| Context | Offered |
|---|---|
| `FROM`, `JOIN`, `UPDATE`, `INTO`, `TABLE`, `VIEW` | CTEs in scope, schemas (databases on MySQL), tables, views and materialised views; after `schema.`, that schema's objects; clause keywords (`JOIN`, `WHERE`, `ON`, `AS`, …) once a table is named |
| `alias.`, `table.`, `schema.table.` | that table's columns |
| `INSERT INTO table (…)` and `SET` | the target table's bare columns (never alias-qualified: `UPDATE t a SET a.x = 1` is invalid on PostgreSQL and SQLite) |
| `SELECT`, `WHERE`, `ON`, `HAVING`, `GROUP BY`, `ORDER BY`, `USING`, `RETURNING`, `OUTPUT` | columns of the statement's tables (alias-qualified when they have one), functions (curated built-ins and user-defined), and clause-relevant keywords (`AND`, `OR`, `IN`, `IS`, `NULL`, `CASE`, `DISTINCT`, …) |
| `EXEC`, `CALL` | procedures (after `schema.`, that schema's); on PostgreSQL, functions after `SELECT` too |
| anywhere else | the dialect's keywords |

- **Statement parsing:** a small, dedicated, dialect-aware SQL tokenizer
  (~150 lines, along the lines of `internal/db/readonly.go` and
  `internal/db/gosplit.go`) rather than Chroma's highlighters, whose token
  types and coalescing vary across dialects and break on half-written SQL.
  It skips strings (`'…'`, PostgreSQL dollar-quotes) and comments (`--`,
  `/* */`, MySQL `#`), isolates the statement containing the cursor (`;`
  and SQL Server `GO`), scans past the cursor so `SELECT | FROM t` sees
  `t`, and tracks CTEs (`WITH name AS (…)`) and parenthesis depth for
  subqueries. Statements need not be complete or valid.
- **Matching and ranking:** case-insensitive in tiers — prefix matches
  first (`cust` → `customers`), then word-boundary / `snake_case` segment
  matches (`cust` → `old_customers`, `uid` → `user_id`), then substring.
  Within a tier, default-schema objects and primary-key columns rank
  higher.
- **Quoting and insertion:** names are quoted when needed in the tab's
  dialect via the same rules as the explorer's scripts (exporting
  `quoter.ident` from `internal/db/script.go`). If the user already typed
  an opening quote (`"`, `[`, `` ` ``), the replacement span consumes it
  so quotes are never doubled. Objects outside the default schema show
  their schema in the list and insert schema-qualified unless already
  typed after `schema.`.
- **Built-in functions:** a small curated static list (~30 standard SQL
  functions plus ~15–20 dialect staples per engine, e.g. `DATE_TRUNC`,
  `DATEADD`, `GROUP_CONCAT`) is included alongside user-defined routines
  so function completion works offline and covers what people type most.
- **Keyword casing:** matches the typed prefix (lowercase when the user
  types lowercase, uppercase otherwise).

## Where the names come from

- **Dedicated catalog queries:** two lightweight single-query methods on
  `cataloger`/`Pool` rather than `Pool.Children` (N+1 tree walk per
  schema) or `Pool.Describe` (5–6 queries per table including indexes and
  foreign keys):
  - `CatalogObjects(ctx, database)` returns the active default schema
    (`current_schema()`, `SCHEMA_NAME()`, `DATABASE()`) plus schemas,
    tables, views, materialised views, functions and procedures in one
    round-trip.
  - `TableColumns(ctx, database, schema, table)` returns `(name, type,
    primary)` in one query.
- **Per-database cache:** keyed by `(connection, database)` and shared
  across tabs, filled in the background — objects on first completion, a
  table's columns the first time they are needed. In-flight requests are
  deduplicated and failures are backed off briefly so a dropped connection
  or permission error does not retry on every keystroke.
- **Non-blocking updates:** the editor never waits for the database. Until
  names arrive, keywords and built-in functions are offered with a subtle
  loading indicator, and the list updates when they arrive without jumping
  the highlight if the user has already moved with `↑`/`↓`. Tabs with no
  connection still complete keywords and built-in functions.
- **Cache invalidation:** changing a tab's context switches which database
  cache it uses without dropping the old one. A database's cache is
  dropped when the explorer refreshes (`r`) that database or any node
  under it, when a connection is disconnected (`x`), edited (`e`) or
  deleted (`d`), and when a DDL statement succeeds in a query tab.

## Using it

- **Trigger:** a remappable `complete` action in `config.Actions` with
  defaults `ctrl+space`, `ctrl+@` (legacy NUL) and `leader space`
  (`ctrl+g` then space), so it integrates with `keymap.go` and the help
  overlay.
- **Auto-open:** opens on its own after `.` and after 2 typed characters
  of a word, unless changed in `config.toml` (`autocomplete = "auto"` by
  default, `"manual"` for `ctrl+space` only, `"off"` to disable). Never
  auto-opens inside strings, comments or numbers, right after `AS `, or on
  paste/undo.
- **Placement:** rendered as a top-level `lipgloss.NewCompositor` layer in
  `Model.render()` anchored to `m.query.Cursor()`, not clipped inside the
  query pane (whose default height is 35% of the terminal). Shows up to
  ten rows, each with its kind (table, view, materialised view, column and
  its type, function, procedure, keyword). Flips above the cursor when
  near the bottom, clamps horizontally, and keeps the terminal cursor
  visible.
- **Keys while open:**
  - **`tab`** always accepts.
  - **`enter`** accepts when the user moved the highlight (`↑`/`↓`,
    `ctrl+n`/`ctrl+p`) or opened the list manually (`ctrl+space`); when
    auto-opened without an explicit move, `enter` closes the list and
    inserts a newline so multi-line typing (`FROM users⏎`) is never
    hijacked.
  - **`↑`/`↓`** and **`ctrl+n`/`ctrl+p`** move; **`esc`** closes (taking
    precedence over cancelling a running query); typing continues
    narrowing. Horizontal cursor moves, mouse clicks, tab/focus changes,
    paste, undo/redo and running the query dismiss it.
- **Undo:** accepting replaces the prefix atomically as one `editOther`
  undo step (`ReplaceRange` on `editor.Model`), so `ctrl+z` reverts the
  accepted completion cleanly.

## Elsewhere

- Autocomplete lives in `QueryPane` (and a dedicated completion package),
  not inside `editor.Model`, so the cell editor (plain text and JSON) and
  the agent chat input stay unaffected.
- README (Editor feature, Keys, Configuration), `config.Actions`, the
  `config.toml` template, and the key tables in `internal/ui/keys.go` need
  updating (`TestKeyTablesMatchHandlers` verifies the key tables).

## Open decisions

1. **Unconnected saved connections:** if a tab has a saved connection that
   is not open yet (e.g. after restoring a session), should auto-open
   connect in the background, or wait until the user either opens the
   connection or presses `ctrl+space`? Passwordless/keychain-refused
   connections must never pop up a password prompt mid-keystroke.
   Recommended: only auto-load once `pool.Connected()`, and allow explicit
   `ctrl+space` to connect (skipping password prompts).
2. **Keyword casing:** follow the typed prefix (`sel` → `select`, `SEL` →
   `SELECT`), or always uppercase SQL keywords? Recommended: follow the
   typed prefix when non-empty, uppercase on empty prefix (`ctrl+space`).

## Later

- **Foreign-key `ON` suggestions:** after `JOIN other o ON `, suggest
  join predicates (`o.id = t.other_id`) using the foreign-key
  introspection rimor already has across all four engines.
