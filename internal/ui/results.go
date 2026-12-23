package ui

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	tea "charm.land/bubbletea/v2"

	"rimor.dev/internal/db"
)

const maxColumnWidth = 40

// run is one execution of a tab's SQL and what came of it.
type run struct {
	gen     int
	query   string
	line    int // buffer line where the query starts (0-based)
	col     int // buffer column of the query's first character
	started time.Time
	cancel  context.CancelFunc
	running bool // executing; the result is not back yet
	change  bool // applied the tab's change (see change.go)

	res *db.Result
	err *db.Error

	// A batch may return several results (see batch.go): the one shown,
	// each one's view, and whether the messages are shown instead.
	cur      int
	views    map[int]*setView
	messages bool
	msgTop   int // first message line shown
}

// setView is what the results pane keeps for one result set.
type setView struct {
	grid grid
	// Where the result comes from, found when a cell is first opened for
	// editing; originErr is why it cannot be edited.
	origin    *db.Origin
	originErr error
}

// set is the result set shown, or nil.
func (r *run) set() *db.RowSet {
	if r.res == nil {
		return nil
	}
	sets := r.res.Sets()
	if len(sets) == 0 {
		return nil
	}
	return sets[min(r.cur, len(sets)-1)]
}

// view is the shown result set's view.
func (r *run) view() *setView {
	if r.views == nil {
		r.views = map[int]*setView{}
	}
	v := r.views[r.cur]
	if v == nil {
		v = &setView{}
		r.views[r.cur] = v
	}
	return v
}

// fetching reports whether rows are still arriving.
func (r *run) fetching() bool { return r.res != nil && r.res.Fetching() }

// busy reports whether the run still uses the tab's session.
func (r *run) busy() bool { return r != nil && (r.running || r.fetching()) }

type runDoneMsg struct {
	tab     *tab
	gen     int
	res     *db.Result
	err     error
	session *sql.Conn
}

// rowsMsg reports that more rows arrived, or that fetching ended.
type rowsMsg struct {
	tab *tab
	gen int
}

// rowsRefresh is how often the grid redraws while rows arrive.
const rowsRefresh = 80 * time.Millisecond

// watchRows waits for the next batch of rows.
func watchRows(t *tab, gen int, res *db.Result) tea.Cmd {
	return func() tea.Msg {
		<-res.Updated()
		if res.Fetching() {
			time.Sleep(rowsRefresh) // batch redraws while rows pour in
		}
		return rowsMsg{t, gen}
	}
}

// Run executes the selection, or the whole tab, on the tab's session.
func (q *QueryPane) Run(t *tab) tea.Cmd { return q.run(t, false) }

// run is Run; force applies a change tab over someone else's change.
func (q *QueryPane) run(t *tab, force bool) tea.Cmd {
	if t.busy() {
		return nil
	}
	q.notice = "" // such as the agent's reminder to review
	if t.ctx.conn == nil {
		q.notice = errorStyle.Render("Choose a connection first (^e)")
		return nil
	}
	text := t.ed.SelectedText()
	line, col := 0, 0
	if text != "" {
		line, col, _ = t.ed.SelectionStart()
	} else {
		text = t.ed.Text()
	}
	if strings.TrimSpace(text) == "" {
		q.notice = mutedStyle.Render("Nothing to run")
		return nil
	}
	var change *db.Change
	if t.change != nil && line == 0 && col == 0 && text == t.ed.Text() {
		if reason := t.cannotChange(); reason != "" {
			q.notice = errorStyle.Render(reason)
			return nil
		}
		c := *t.change
		change = &c
	}

	if t.session != nil && t.sessionCtx != t.ctx {
		t.dropSession()
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.runs++
	t.run = &run{gen: t.runs, query: text, line: line, col: col, started: time.Now(), cancel: cancel, running: true, change: change != nil}
	t.sessionCtx = t.ctx

	gen, pool, database, session := t.runs, t.ctx.conn.pool, t.ctx.database, t.session
	inTx := session != nil && t.tx.Open
	cfg := t.ctx.conn.cfg()
	opts := db.RunOptions{
		MemoryLimit: q.memoryLimit, Cancel: cancel,
		// SQL Server cannot make a session read-only; rimor checks instead.
		CheckReadOnly: cfg.ReadOnly && cfg.Driver == db.SQLServer,
		Driver:        cfg.Driver,
	}
	exec := func() tea.Msg {
		for attempt := 0; ; attempt++ {
			if session == nil {
				s, err := pool.Session(ctx, database)
				if err != nil {
					cancel()
					return runDoneMsg{tab: t, gen: gen, err: err}
				}
				session = s
			}
			// Run releases the context itself, when the statement or the
			// fetch of its rows ends.
			var res *db.Result
			var err error
			if change != nil {
				res, err = db.ApplyChange(ctx, session, *change, text, opts, force)
			} else {
				res, err = db.Run(ctx, session, text, opts)
			}
			if err != nil && inTx && db.IsConnLost(err) {
				// A fresh session would run it outside the transaction.
				return runDoneMsg{tab: t, gen: gen, err: fmt.Errorf("%w: %w", errTxLost, err), session: session}
			}
			if err != nil && attempt == 0 && db.IsConnLost(err) {
				if cfg.DAC {
					// Close synchronously so SQL Server releases its single DAC
					// slot before dialing again.
					pool.Release(session)
				} else {
					go pool.Release(session) // the connection went away; retry on a fresh one
				}
				session = nil
				ctx, cancel = context.WithCancel(context.Background())
				opts.Cancel = cancel
				continue
			}
			return runDoneMsg{tab: t, gen: gen, res: res, err: err, session: session}
		}
	}

	if q.running() == 1 {
		return tea.Batch(exec, q.spinner.Tick)
	}
	return exec
}

// running counts tabs whose runs still use their session.
func (q *QueryPane) running() int {
	n := 0
	for _, t := range q.tabs {
		if t.run.busy() {
			n++
		}
	}
	return n
}

// finish records the outcome of a run and starts watching its rows.
func (q *QueryPane) finish(msg runDoneMsg) tea.Cmd {
	t := msg.tab
	if msg.session != nil && msg.session != t.session {
		t.dropSession()
		t.session = msg.session
	}
	r := t.run
	if r == nil || r.gen != msg.gen {
		t.releaseIfStale()
		return nil
	}
	r.running = false
	r.res = msg.res
	if msg.err != nil {
		e := db.Describe(msg.err)
		r.err = &e
		if errors.As(msg.err, new(*db.ChangedError)) {
			r.change = false // nothing was applied
		}
		if db.IsConnLost(msg.err) {
			t.dropSession()
		}
	}
	t.releaseIfStale()
	if r.res != nil && r.res.Fetching() {
		return watchRows(t, r.gen, r.res)
	}
	return q.checkTx(t)
}

// rowsArrived handles a rowsMsg: keep watching until fetching ends.
func (q *QueryPane) rowsArrived(msg rowsMsg) tea.Cmd {
	t := msg.tab
	r := t.run
	if r == nil || r.gen != msg.gen || r.res == nil {
		return nil
	}
	if r.res.Fetching() {
		return watchRows(t, r.gen, r.res)
	}
	// Failed before any row: show it as an error. The results and messages
	// of a batch stay one key away.
	if err := firstErrorWithoutRows(r.res); err != nil {
		e := db.Describe(err)
		r.err = &e
	}
	t.releaseIfStale()
	return q.checkTx(t)
}

// releaseIfStale drops the session once the run is over if the tab was
// closed or moved to another context meanwhile.
func (t *tab) releaseIfStale() {
	if (t.closed || t.sessionCtx != t.ctx) && !t.run.busy() {
		t.dropSession()
	}
}

// cancelRun stops the tab's statement, or the fetch of its rows; rows
// fetched so far stay.
func (t *tab) cancelRun() bool {
	switch {
	case t.run == nil:
		return false
	case t.run.running:
		t.run.cancel()
		return true
	case t.run.fetching():
		t.run.res.Stop()
		return true
	}
	return false
}

// dropSession gives the session back. Closing waits for open rows, so it
// happens in the background; callers stop any fetch first. For a SQL Server
// DAC, closing runs synchronously so the server's sole admin slot is free
// before another operation dials.
func (t *tab) dropSession() {
	if t.session == nil {
		return
	}
	s := t.session
	t.tx = db.TxState{} // closing rolls it back
	if conn := t.sessionCtx.conn; conn != nil {
		if conn.cfg().DAC {
			conn.pool.Release(s)
		} else {
			go conn.pool.Release(s)
		}
	} else {
		go db.CloseSession(s)
	}
	t.session = nil
}

// ── Results pane ────────────────────────────────────────────────────────────

// ResultsPane shows the outcome of the active tab's last run.
type ResultsPane struct {
	width, height int
	runKey        string // the run key for hints, as the terminal reports it
	memoryLimit   int64  // for the "stopped at the limit" status
	notice        string // shown in the footer until the next key
}

func (rp *ResultsPane) SetSize(width, height int) { rp.width, rp.height = width, height }

func (rp *ResultsPane) Update(msg tea.KeyPressMsg, t *tab) tea.Cmd {
	rp.notice = ""
	if t == nil || t.run == nil {
		return nil
	}
	if msg.String() == "esc" && t.cancelRun() {
		return nil
	}
	r := t.run
	if r.err != nil && !r.messages && !r.running {
		switch msg.String() {
		case "y":
			rp.notice = okStyle.Render("✓ error copied")
			return tea.SetClipboard(errorText(r))
		case "enter":
			return func() tea.Msg { return openErrorMsg{t} }
		}
	}
	if r.res == nil {
		return nil
	}
	page := max(rp.height-3, 1)
	switch msg.String() {
	case "m":
		if msgs, _ := runMessages(r); len(msgs) > 0 {
			r.messages = !r.messages
		}
		return nil
	case "]":
		r.switchSet(1)
		return nil
	case "[":
		r.switchSet(-1)
		return nil
	}
	if r.messages {
		return rp.messagesKey(msg, r, page)
	}
	set := r.set()
	if set == nil {
		return nil
	}
	g := &r.view().grid
	n, cols := set.Len(), len(set.Columns())
	switch msg.String() {
	case "up", "k":
		g.row--
	case "down", "j":
		g.row++
	case "left", "h":
		g.col--
	case "right", "l":
		g.col++
	case "pgup", "ctrl+u":
		g.row -= page
	case "pgdown", "ctrl+d":
		g.row += page
	case "g", "ctrl+home":
		g.row = 0
	case "G", "ctrl+end":
		g.row = n - 1
	case "home", "0":
		g.col = 0
	case "end", "$":
		g.col = cols - 1
	case "y":
		if g.row < n {
			return tea.SetClipboard(set.Cell(g.row, g.col).Text)
		}
	case "enter":
		if g.row < n {
			row, col := g.row, g.col
			return func() tea.Msg { return openCellMsg{t, row, col} }
		}
	case "e":
		return func() tea.Msg { return exportRequestMsg{t} }
	case "Y":
		if g.row < n {
			cells := make([]string, cols)
			for c := range cells {
				cells[c] = set.Cell(g.row, c).Text
			}
			return tea.SetClipboard(strings.Join(cells, "\t"))
		}
	}
	g.clamp(set)
	return nil
}

func (rp *ResultsPane) View(t *tab, spin string, focused bool) string {
	if t == nil || t.run == nil {
		return rp.center(mutedStyle.Italic(true).Render("Run a query to see results") + "\n\n" +
			hints(rp.runKey, "run"))
	}
	r := t.run
	switch {
	case r.running:
		elapsed := time.Since(r.started).Truncate(100 * time.Millisecond)
		return rp.center(accentStyle.Render(spin) + " " + textStyle.Render("Running") +
			mutedStyle.Render("  "+elapsed.String()) + "\n\n" + hints("esc", "cancel"))
	case r.messages:
		return rp.messagesView(r)
	case r.err != nil:
		return rp.errorView(r)
	case r.set() != nil:
		return r.view().grid.render(r.set(), rp.width, rp.height, focused)
	}
	more := ""
	if msgs, _ := runMessages(r); len(msgs) > 0 {
		more = "\n\n" + hints("m", "messages")
	}
	if r.res.HasAffected {
		return rp.center(okStyle.Render("✓ ") + textStyle.Bold(true).Render(plural(r.res.RowsAffected, "row")+" affected") +
			"\n\n" + mutedStyle.Render(formatDuration(r.res.Duration)) + more)
	}
	return rp.center(okStyle.Render("✓ ") + textStyle.Bold(true).Render("Statement executed") +
		"\n\n" + mutedStyle.Render(formatDuration(r.res.Duration)) + more)
}

func (rp *ResultsPane) center(s string) string {
	return lipgloss.Place(rp.width, rp.height, lipgloss.Center, lipgloss.Center, s)
}

// Status summarises the result for the pane's bottom border: the row
// count, live while rows arrive, and why fetching stopped early.
func (rp *ResultsPane) Status(t *tab, spin string) string {
	if t == nil || t.run == nil {
		return ""
	}
	r := t.run
	switch {
	case r.running:
		return accentStyle.Render(spin) + mutedStyle.Render(" running")
	case r.err != nil:
		return errorStyle.Render("✗ failed")
	case r.set() == nil:
		return okStyle.Render("✓ ") + mutedStyle.Render(formatDuration(r.res.Duration)) + batchStatus(r)
	}

	which := ""
	if n := len(r.res.Sets()); n > 1 {
		which = accentStyle.Render(fmt.Sprintf("[%d/%d]", r.cur+1, n)) + " " // result, not row: [ and ] switch
	}
	p := r.set().Progress()
	rows := textStyle.Render(plural(int64(p.Rows), "row"))
	if !p.Done {
		return which + accentStyle.Render(spin+" ") + rows + mutedStyle.Render(" · fetching")
	}
	if r.res.Fetching() {
		return which + okStyle.Render("✓ ") + rows + accentStyle.Render(" "+spin) + mutedStyle.Render(" reading the batch")
	}
	s := which + okStyle.Render("✓ ") + rows
	switch {
	case p.Err != nil:
		s = errorStyle.Render("✗ ") + rows + errorStyle.Render(" · "+firstLine(db.Describe(p.Err).Message))
	case p.Stopped == db.StopLimit:
		s += mutedStyle.Render(" · stopped at the " + formatBytes(rp.memoryLimit) + " limit")
	case p.Stopped == db.StopCancelled:
		s += mutedStyle.Render(" · stopped")
	}
	return s + mutedStyle.Render(" · "+formatDuration(r.res.Duration+p.Elapsed)) + batchStatus(r)
}

// Footer shows the cell position and the current column's type.
func (rp *ResultsPane) Footer(t *tab, focused bool) string {
	if t == nil || t.run == nil || t.run.running {
		return ""
	}
	r := t.run
	if r.err != nil && !r.messages {
		switch {
		case rp.notice != "":
			return rp.notice
		case !focused:
			return ""
		}
		s := hints("⏎", "select text", "y", "copy")
		if r.res != nil {
			if more := batchHints(r, focused); more != "" {
				s += mutedStyle.Render(" · ") + more
			}
		}
		return s
	}
	if r.res == nil {
		return ""
	}
	if r.messages || r.set() == nil || r.err != nil {
		return batchHints(r, focused)
	}
	g, set := &r.view().grid, r.set()
	n := set.Len()
	col := set.Columns()[g.col]
	pos := fmt.Sprintf("%s/%s · %s", groupDigits(int64(min(g.row+1, n))), groupDigits(int64(n)), col.Name)
	// The type, unless the batch's keys need the room.
	if col.Type != "" && batchHints(r, focused) == "" {
		pos += " " + strings.ToLower(col.Type)
	}
	s := mutedStyle.Render(pos)
	switch {
	case focused && t.run.fetching():
		s += "  " + hints("esc", "stop")
	case rp.notice != "":
		s += "  " + rp.notice
	case batchHints(r, focused) != "":
		s += "  " + batchHints(r, focused)
	case focused:
		s += "  " + hints("⏎", "open", "y", "copy")
	}
	return s
}

// formatBytes renders a size in binary units: 512 MB, 1.5 GB.
func formatBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return strconv.FormatFloat(float64(n)/(1<<30), 'f', -1, 64) + " GB"
	case n >= 1<<20:
		return strconv.FormatInt(n>>20, 10) + " MB"
	}
	return strconv.FormatInt(n>>10, 10) + " KB"
}

func plural(n int64, word string) string {
	s := groupDigits(n) + " " + word
	if n != 1 {
		s += "s"
	}
	return s
}

func groupDigits(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

func formatDuration(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return "<1 ms"
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 2, 64) + " s"
}

// errorView shows the message, the database's code and, when the driver
// says where, the offending line of the query with a caret.
func (rp *ResultsPane) errorView(r *run) string {
	e := r.err
	inner := max(rp.width-4, 10)
	var rows []string
	add := func(s ...string) { rows = append(rows, s...) }

	head := errorStyle.Bold(true).Render("✗ Query failed")
	if e.Code != "" {
		head += mutedStyle.Render("   " + e.Code)
	}
	add("", head, "")
	for _, l := range wrapLines(e.Message, inner, 6) {
		add(textStyle.Render(l))
	}

	if line, col, ok := errorLocation(r.query, *e); ok {
		lines := strings.Split(r.query, "\n")
		numW := len(strconv.Itoa(r.line + line + 1))
		gutter := func(n string) string {
			return mutedStyle.Render(fmt.Sprintf("%*s │ ", numW, n))
		}
		add("")
		if line > 0 {
			add(gutter(strconv.Itoa(r.line+line)) + mutedStyle.Render(ansi.Truncate(expandTabs(lines[line-1]), inner-numW-3, "…")))
		}
		add(gutter(strconv.Itoa(r.line+line+1)) + textStyle.Render(ansi.Truncate(expandTabs(lines[line]), inner-numW-3, "…")))
		if col >= 0 {
			caretCol := runewidth.StringWidth(expandTabs(string([]rune(lines[line])[:min(col, len([]rune(lines[line])))])))
			add(gutter("") + strings.Repeat(" ", caretCol) + errorStyle.Bold(true).Render("^"))
		}
	}

	label := func(name, text string) {
		for i, l := range wrapLines(text, inner-8, 4) {
			prefix := strings.Repeat(" ", 8)
			if i == 0 {
				prefix = mutedStyle.Render(fmt.Sprintf("%-8s", name))
			}
			add(prefix + titleStyle.Render(l))
		}
	}
	if e.Detail != "" {
		add("")
		label("Detail", e.Detail)
	}
	if e.Hint != "" {
		add("")
		label("Hint", e.Hint)
	}

	return lipgloss.NewStyle().Padding(0, 2).Render(strings.Join(rows, "\n"))
}

// errorLocation maps an error position to a 0-based line and rune column
// inside the query; col is -1 when only the line is known.
func errorLocation(query string, e db.Error) (line, col int, ok bool) {
	lines := strings.Split(query, "\n")
	switch {
	case e.Position > 0:
		offset := e.Position - 1
		for i, l := range lines {
			n := len([]rune(l))
			if offset <= n {
				return i, offset, true
			}
			offset -= n + 1
		}
	case e.Line > 0 && e.Line <= len(lines):
		return e.Line - 1, -1, true
	}
	return 0, 0, false
}

func expandTabs(s string) string { return strings.ReplaceAll(s, "\t", "    ") }

// ── Grid ────────────────────────────────────────────────────────────────────

// grid is the cursor and scroll position over a result set. It scrolls
// vertically by row and horizontally by whole columns.
type grid struct {
	row, col  int
	top, left int
	widths    []int
	measured  int // rows the widths are taken from
}

func (g *grid) clamp(set *db.RowSet) {
	g.row = min(max(g.row, 0), max(set.Len()-1, 0))
	g.col = min(max(g.col, 0), len(set.Columns())-1)
}

func cellText(s string) string {
	return strings.NewReplacer("\r\n", "⏎", "\n", "⏎", "\r", "", "\t", " ").Replace(s)
}

// measureRows is how many leading rows set the initial column widths.
// Rows further down widen columns when they scroll into view, so values
// are never cut short just for being deep in a large result.
const measureRows = 2000

// measure sizes columns from their names and the first rows, as they arrive.
func (g *grid) measure(set *db.RowSet) {
	cols := set.Columns()
	if g.widths == nil {
		g.widths = make([]int, len(cols))
		for i, c := range cols {
			g.widths[i] = min(max(runewidth.StringWidth(c.Name), 1), maxColumnWidth)
		}
	}
	upTo := min(set.Len(), measureRows)
	for r := g.measured; r < upTo; r++ {
		for c := range cols {
			if g.widths[c] < maxColumnWidth {
				g.widths[c] = min(max(g.widths[c], runewidth.StringWidth(cellText(set.Cell(r, c).Text))), maxColumnWidth)
			}
		}
	}
	g.measured = max(g.measured, upTo)
}

// widen grows columns to fit the rows from..to, the ones on screen.
func (g *grid) widen(set *db.RowSet, from, to int) {
	for r := max(from, g.measured); r < to; r++ {
		for c := range g.widths {
			if g.widths[c] < maxColumnWidth {
				g.widths[c] = min(max(g.widths[c], runewidth.StringWidth(cellText(set.Cell(r, c).Text))), maxColumnWidth)
			}
		}
	}
}

const cellGap = 2

func (g *grid) render(set *db.RowSet, width, height int, focused bool) string {
	g.measure(set)
	g.clamp(set)
	columns, n := set.Columns(), set.Len()

	gutterW := len(strconv.Itoa(max(n, 1))) + 1
	avail := width - gutterW - 1
	bodyH := max(height-2, 1)

	// Vertical scroll.
	if g.row < g.top {
		g.top = g.row
	}
	if g.row >= g.top+bodyH {
		g.top = g.row - bodyH + 1
	}
	g.widen(set, g.top, min(g.top+bodyH, n))
	// Horizontal scroll: move the first column until the cursor column fits.
	if g.col < g.left {
		g.left = g.col
	}
	for g.left < g.col && g.span(g.left, g.col) > avail {
		g.left++
	}

	// Columns that fit, the last one possibly clipped.
	var cols []int
	used := 0
	for c := g.left; c < len(columns) && used < avail; c++ {
		cols = append(cols, c)
		used += g.widths[c] + cellGap
	}
	numeric := make([]bool, len(columns))
	for _, c := range cols {
		numeric[c] = set.Numeric(c)
	}

	plain := lipgloss.NewStyle()
	var out []string

	// Header and rule.
	var h strings.Builder
	h.WriteString(strings.Repeat(" ", gutterW+1))
	for _, c := range cols {
		st := textStyle.Bold(true)
		if c == g.col {
			st = accentStyle.Bold(true)
		}
		h.WriteString(st.Render(pad(columns[c].Name, g.widths[c], numeric[c])))
		h.WriteString(strings.Repeat(" ", cellGap))
	}
	out = append(out, fit(h.String(), width, plain))
	rule := strings.Repeat("─", width)
	if g.left > 0 {
		rule = "‹" + rule[len("─"):]
	}
	if len(cols) > 0 && (cols[len(cols)-1] < len(columns)-1 || used-cellGap > avail) {
		rule = strings.TrimSuffix(rule, "─") + "›"
	}
	out = append(out, borderStyle.Render(rule))

	if n == 0 {
		note := "no rows"
		if !set.Progress().Done {
			note = "waiting for rows…"
		}
		out = append(out, strings.Repeat(" ", gutterW+1)+mutedStyle.Italic(true).Render(note))
	}
	for r := g.top; r < min(g.top+bodyH, n); r++ {
		current := r == g.row
		bg := func(s lipgloss.Style) lipgloss.Style {
			if current && focused {
				return onCursor(s)
			}
			return s
		}
		var b strings.Builder
		num := mutedStyle
		if current {
			num = accentStyle
		}
		b.WriteString(bg(num).Render(fmt.Sprintf("%*d", gutterW, r+1)) + bg(plain).Render(" "))
		for _, c := range cols {
			v := set.Cell(r, c)
			st := textStyle
			if v.Null {
				st = mutedStyle.Italic(true)
			}
			st = bg(st)
			if current && c == g.col && focused {
				st = onSelection(st).Bold(true)
			}
			b.WriteString(st.Render(pad(cellText(v.Text), g.widths[c], numeric[c])))
			b.WriteString(bg(plain).Render(strings.Repeat(" ", cellGap)))
		}
		out = append(out, fit(b.String(), width, bg(plain)))
	}
	return strings.Join(out, "\n")
}

// span is the width of columns from..to inclusive.
func (g *grid) span(from, to int) int {
	w := 0
	for c := from; c <= to; c++ {
		w += g.widths[c] + cellGap
	}
	return w - cellGap
}

// pad fits s into width cells, truncating with an ellipsis, and aligns it.
func pad(s string, width int, right bool) string {
	if runewidth.StringWidth(s) > width {
		s = runewidth.Truncate(s, width, "…")
	}
	gap := strings.Repeat(" ", max(width-runewidth.StringWidth(s), 0))
	if right {
		return gap + s
	}
	return s + gap
}

// fit clips a rendered row to width and pads it with the given style.
func fit(s string, width int, padStyle lipgloss.Style) string {
	s = ansi.Truncate(s, width, "")
	if w := lipgloss.Width(s); w < width {
		s += padStyle.Render(strings.Repeat(" ", width-w))
	}
	return s
}
