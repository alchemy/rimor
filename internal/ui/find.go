package ui

import (
	"regexp"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	tea "charm.land/bubbletea/v2"

	"rimor.dev/internal/editor"
)

// Finding and replacing text in a query tab (ctrl+f): a box over the top
// right corner of the editor. Its fields are editors of one line, so
// moving, selecting, cut, copy, paste and undo work in them as they do in
// the query, and act on them alone while they have the focus. ctrl+f, or
// a click, moves the focus between the box and the query, and the box
// stays until esc. Keys that are not about text, such as run and save,
// act on the tab from either place.
//
// As the user types, the first match from where they began is shown and
// every other one marked. F3 and shift+F3 find the last text again with
// the box closed.

// findPlace is where the keys go while the box is open.
type findPlace int

const (
	inFind findPlace = iota
	inReplace
	inQuery // the query's editor
)

// finder is the find box's state. It belongs to one tab, the one active
// when it opened; switching tabs closes it.
type finder struct {
	tab        *tab
	at         findPlace
	text, with *editor.Model // the fields
	replacing  bool          // the replace field shows

	query   editor.Query    // as last searched; its options are the toggles
	pattern *editor.Pattern // nil without a text, or a valid one
	err     error           // what is wrong with the regular expression

	// from is where finding as you type starts: the cursor and selection
	// when the box took the focus, or after going to another match.
	from editor.Mark
}

// lastFind is what a closed box leaves for F3 and the next ctrl+f.
type lastFind struct {
	query editor.Query
	with  string
}

func newFindField(placeholder, text string) *editor.Model {
	ed := editor.New(editorTheme)
	ed.SingleLine, ed.NoLineNumbers = true, true
	ed.Placeholder = placeholder
	ed.SetLanguage(editor.Plain)
	ed.SetText(text)
	ed.Focus()
	return ed
}

// openFind opens the box on t, or gives an open one the focus. A
// selection of one line becomes what to find; else the last text found
// does. Nothing moves in the query until the user types or steps.
func (q *QueryPane) openFind(t *tab) {
	f := q.find
	if f == nil {
		f = &finder{
			tab:   t,
			text:  newFindField("find", q.last.query.Text),
			with:  newFindField("replace with", q.last.with),
			query: q.last.query,
		}
		q.find = f
	}
	f.at = inFind
	f.from = t.ed.Mark()
	if s := t.ed.SelectedText(); s != "" && !strings.Contains(s, "\n") {
		if f.query.Regex {
			s = regexp.QuoteMeta(s)
		}
		f.text.SetText(s)
	}
	f.text.SelectAll()
	f.compile()
	q.placeFind()
}

// closeFind closes the box, leaving the cursor on the match.
func (q *QueryPane) closeFind() {
	f := q.find
	if f == nil {
		return
	}
	if f.query.Text != "" {
		q.last = lastFind{f.query, f.with.Text()}
	}
	q.find = nil
	f.tab.ed.Highlight(nil)
	f.tab.ed.Cover(0, 0)
}

// inFindBox reports whether the box has the pane's keys.
func (q *QueryPane) inFindBox() bool { return q.find != nil && q.find.at != inQuery }

// field is the field with the focus, or nil.
func (f *finder) field() *editor.Model {
	switch f.at {
	case inFind:
		return f.text
	case inReplace:
		return f.with
	}
	return nil
}

// compile prepares what the find field and the toggles say.
func (f *finder) compile() {
	f.query.Text = f.text.Text()
	f.pattern, f.err = editor.Compile(f.query)
	f.tab.ed.Highlight(f.pattern)
}

// search shows the first match from where finding began; without one, the
// cursor and the selection go back there.
func (f *finder) search() {
	f.compile()
	if !f.tab.ed.FindFrom(f.pattern, f.from) {
		f.tab.ed.Restore(f.from)
	}
}

// step goes to the next or previous match.
func (f *finder) step(forward bool) {
	if f.tab.ed.Find(f.pattern, forward) {
		f.from = f.tab.ed.Mark()
	}
}

// updateField gives a message to a field, and finds again if it changed
// what to find.
func (f *finder) updateField(field *editor.Model, msg tea.Msg) tea.Cmd {
	cmd := field.Update(msg)
	if f.text.Text() != f.query.Text {
		f.search()
	}
	return cmd
}

// handleFindKey handles the keys that are the box's own while it has the
// focus. The pane's commands come next, and the rest edit the field.
func (q *QueryPane) handleFindKey(msg tea.KeyPressMsg) (handled bool) {
	f := q.find
	switch msg.String() {
	case "esc":
		q.closeFind()
	case "enter":
		if f.at == inReplace {
			f.tab.ed.Replace(f.pattern, f.with.Text())
			f.from = f.tab.ed.Mark()
		} else {
			f.step(true)
		}
	case "down", "ctrl+n", "f3":
		f.step(true)
	case "shift+enter", "up", "ctrl+p", "shift+f3":
		f.step(false)
	case "ctrl+r":
		if f.at == inReplace {
			q.replaceAll()
		}
	case "tab", "shift+tab":
		if f.at == inFind {
			f.at, f.replacing = inReplace, true
			f.with.SelectAll()
		} else {
			f.at = inFind
		}
		q.placeFind()
	case "ctrl+f":
		f.at = inQuery
	case "alt+c":
		f.query.Case = !f.query.Case
		f.search()
	case "alt+w":
		f.query.Word = !f.query.Word
		f.search()
	case "alt+r":
		f.query.Regex = !f.query.Regex
		f.search()
	case "ctrl+u":
		f.field().ReplaceText("")
		f.updateField(f.field(), nil)
	default:
		return false
	}
	return true
}

func (q *QueryPane) replaceAll() {
	f := q.find
	n := f.tab.ed.ReplaceAll(f.pattern, f.with.Text())
	f.from = f.tab.ed.Mark()
	switch n {
	case 0:
		q.notice = mutedStyle.Render("nothing to replace")
	case 1:
		q.notice = okStyle.Render("✓ 1 match replaced")
	default:
		q.notice = okStyle.Render("✓ " + strconv.Itoa(n) + " matches replaced")
	}
}

// findAgain is F3 in the query: the box's text while it is open, else the
// last text found, saying which match it is.
func (q *QueryPane) findAgain(t *tab, forward bool) {
	if q.find != nil {
		q.find.step(forward)
		return
	}
	p, err := editor.Compile(q.last.query)
	if p == nil || err != nil {
		return
	}
	text := strconv.Quote(q.last.query.Text)
	if !t.ed.Find(p, forward) {
		q.notice = mutedStyle.Render(text + ": no match")
		return
	}
	i, n := t.ed.Matches(p)
	q.notice = mutedStyle.Render(text + ": " + strconv.Itoa(i) + " of " + strconv.Itoa(n))
}

// ── The box ─────────────────────────────────────────────────────────────────

const (
	findWidth = 44 // at most, borders included

	findLabel, replaceLabel = " find    ", " replace "
	findCountWidth          = 13 // in the box without borders
)

// findBox is where the box is in the pane, and what it shows.
type findBox struct {
	x, width, height int
	bordered         bool
	fields           []findPlace // one row each
	fieldX           int         // of the text, in the pane
}

// findBox lays the box out. In a pane too low for its borders it goes
// without, and in a very low one it shows only the field in use.
func (q *QueryPane) findBox() findBox {
	f := q.find
	b := findBox{width: min(findWidth, q.width), fields: []findPlace{inFind}}
	if f.replacing {
		b.fields = append(b.fields, inReplace)
	}
	b.x = q.width - b.width
	b.height = len(b.fields) + 2
	b.bordered = q.height >= b.height+2
	if b.bordered {
		b.fieldX = b.x + 2
		return b
	}
	if q.height <= len(b.fields) {
		b.fields = []findPlace{inFind}
		if f.at == inReplace {
			b.fields[0] = inReplace
		}
	}
	b.height = len(b.fields)
	b.fieldX = b.x + lipgloss.Width(findLabel)
	return b
}

// placeFind sizes the fields for the box, and tells the editor what the
// box hides.
func (q *QueryPane) placeFind() {
	b := q.findBox()
	width := b.width - 4
	if !b.bordered {
		width = b.width - lipgloss.Width(findLabel) - findCountWidth
	}
	q.find.text.SetSize(max(width, 1), 1)
	q.find.with.SetSize(max(width, 1), 1)
	q.find.tab.ed.Cover(b.width, b.height)
}

// clickFind handles a click in the pane while the box is open: on a field
// it puts the cursor there, elsewhere in the box it gives the box the
// focus, and outside it gives it to the query.
func (q *QueryPane) clickFind(x, y int) {
	f := q.find
	b := q.findBox()
	if x < b.x || y >= b.height {
		f.at = inQuery
		return
	}
	row := y
	if b.bordered {
		row--
	}
	if row < 0 || row >= len(b.fields) {
		if f.at == inQuery {
			f.at, f.from = inFind, f.tab.ed.Mark()
		}
		return
	}
	if f.at == inQuery {
		f.from = f.tab.ed.Mark()
	}
	f.at = b.fields[row]
	f.field().SetCursorCell(x-b.fieldX, 0)
}

// findCursor is where the terminal cursor goes while the box has the focus.
func (q *QueryPane) findCursor() (x, y int) {
	b := q.findBox()
	f := q.find
	for i, p := range b.fields {
		if p == f.at {
			y = i
		}
	}
	if b.bordered {
		y++
	}
	x, _, _ = f.field().Cursor()
	return b.fieldX + x, y
}

// count says how many matches there are, and which one is shown.
func (f *finder) count() string {
	i, n := f.tab.ed.Matches(f.pattern)
	switch {
	case f.err != nil:
		return errorStyle.Render("bad pattern")
	case f.pattern == nil:
		return ""
	case n == 0:
		return errorStyle.Render("no match")
	case i > 0:
		return mutedStyle.Render(strconv.Itoa(i) + " of " + strconv.Itoa(n))
	case n == 1:
		return mutedStyle.Render("1 match")
	}
	return mutedStyle.Render(strconv.Itoa(n) + " matches")
}

// toggles draws the search options with their keys, those that are on
// standing out.
func (f *finder) toggles(width int) string {
	alt := "alt+"
	if width < findWidth {
		alt = "" // the help has the whole key
	}
	var parts []string
	for _, o := range []struct {
		key, name string
		on        bool
	}{{"c", "case", f.query.Case}, {"w", "word", f.query.Word}, {"r", "regex", f.query.Regex}} {
		name := mutedStyle.Render(o.name)
		if o.on {
			name = onSelection(accentStyle.Bold(true)).Render(o.name)
		}
		parts = append(parts, hintKey.Render(alt+o.key)+" "+name)
	}
	return strings.Join(parts, mutedStyle.Render(" · "))
}

// view draws the box.
func (f *finder) view(b findBox, focused bool) string {
	focused = focused && f.at != inQuery
	views := map[findPlace]string{inFind: f.text.View(), inReplace: f.with.View()}
	var rows []string
	if b.bordered {
		for _, p := range b.fields {
			rows = append(rows, " "+views[p])
		}
		box := pane{title: "Find", corner: f.count(), footer: f.toggles(b.width)}
		return box.render(strings.Join(rows, "\n"), b.width, b.height, focused)
	}
	label := titleStyle
	if focused {
		label = accentStyle
	}
	for i, p := range b.fields {
		name := findLabel
		if p == inReplace {
			name = replaceLabel
		}
		row := label.Render(name) + views[p]
		if i == 0 {
			row += " " + f.count()
		}
		row = ansi.Truncate(row, b.width, "…")
		rows = append(rows, row+strings.Repeat(" ", max(b.width-lipgloss.Width(row), 0)))
	}
	return strings.Join(rows, "\n")
}

// findOver draws the box over the editor's view.
func (q *QueryPane) findOver(body string) string {
	b := q.findBox()
	return lipgloss.NewCompositor(
		lipgloss.NewLayer(body),
		lipgloss.NewLayer(q.find.view(b, q.focused)).X(b.x).Z(1),
	).Render()
}

// findHints is the pane's footer while the box has the focus.
func (f *finder) findHints() string {
	switch {
	case f.err != nil:
		return errorStyle.Render(ansi.Truncate(f.err.Error(), 50, "…"))
	case f.at == inReplace:
		return hints("⏎", "replace", "^r", "all", "tab", "find", "esc", "close")
	}
	return hints("⏎ ↓", "next", "↑", "previous", "tab", "replace", "^f", "to the query", "esc", "close")
}
