package ui

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	tea "charm.land/bubbletea/v2"
)

// Finding text in the query editor (ctrl+f): a bar below the text takes
// what to find, ignoring case. As the user types, the first match from
// where they began is selected and every other one marked; enter and the
// arrows step through them. Closing the bar leaves the match selected.
// F3 and shift+F3 find the last text again with the bar closed.

const findLabel = " find "

// finder is the find bar's state. It belongs to one tab, the one active
// when it opened; switching tabs closes it.
type finder struct {
	tab  *tab
	text string
	// prefilled: the text was filled in from the selection or the last
	// search, and typing replaces it.
	prefilled bool
	// from is where finding as you type starts: the cursor, or the start
	// of the selection, when the bar opened.
	fromLine, fromCol int
}

// openFind opens the find bar on t, filled with the selection when it is
// one line, else with the last text found.
func (q *QueryPane) openFind(t *tab) {
	text := t.ed.SelectedText()
	if text == "" || strings.Contains(text, "\n") {
		text = q.lastFind
	}
	line, col := t.ed.CursorPosition()
	if l, c, ok := t.ed.SelectionStart(); ok {
		line, col = l, c
	}
	q.find = &finder{tab: t, text: text, prefilled: text != "", fromLine: line, fromCol: col}
	t.ed.SetSize(q.width, q.editorHeight())
	t.ed.Highlight(text)
	if text != "" {
		t.ed.FindFrom(text, line, col)
	}
}

// closeFind closes the bar, keeping the match selected and remembering
// the text for F3.
func (q *QueryPane) closeFind() {
	f := q.find
	if f == nil {
		return
	}
	if f.text != "" {
		q.lastFind = f.text
	}
	q.find = nil
	f.tab.ed.Highlight("")
	f.tab.ed.SetSize(q.width, q.height)
}

// setFindText changes what is found and selects its first match from
// where finding began; without one, the cursor goes back there.
func (q *QueryPane) setFindText(text string) {
	f := q.find
	f.text, f.prefilled = text, false
	f.tab.ed.Highlight(text)
	if text == "" || !f.tab.ed.FindFrom(text, f.fromLine, f.fromCol) {
		f.tab.ed.SetCursorPosition(f.fromLine, f.fromCol)
	}
}

// editorHeight is the height the active tab's editor gets: all of the
// pane but the find bar's line.
func (q *QueryPane) editorHeight() int {
	if q.find != nil {
		return max(q.height-1, 1)
	}
	return q.height
}

// handleFindKey handles a key while the find bar is open. Keys it does
// not take close the bar and then act as usual: an arrow left moves from
// the match, ctrl+s saves.
func (q *QueryPane) handleFindKey(msg tea.KeyPressMsg) (cmd tea.Cmd, handled bool) {
	f := q.find
	switch msg.String() {
	case "ctrl+v":
		// The clipboard as the editor's ctrl+v reads it, into the bar; it
		// may arrive later, when the bar has closed.
		return f.tab.ed.PasteTo(func(s string) {
			if q.find == f {
				q.typeFind(s)
			}
		}), true
	case "esc":
		q.closeFind()
	case "enter", "down", "ctrl+n", "f3":
		q.findAgain(true)
	case "shift+enter", "up", "ctrl+p", "shift+f3":
		q.findAgain(false)
	case "ctrl+f":
		// Already open: nothing to do.
	case "backspace":
		if f.prefilled {
			q.setFindText("")
		} else if r := []rune(f.text); len(r) > 0 {
			q.setFindText(string(r[:len(r)-1]))
		}
	case "ctrl+u":
		q.setFindText("")
	default:
		if msg.Text == "" || msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) != 0 {
			q.closeFind()
			return nil, false
		}
		q.typeFind(msg.Text)
	}
	return nil, true
}

// typeFind adds typed or pasted text, replacing a prefilled one.
func (q *QueryPane) typeFind(s string) {
	s = strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
	if s == "" {
		return
	}
	if q.find.prefilled {
		q.setFindText(s)
		return
	}
	q.setFindText(q.find.text + s)
}

// findAgain selects the next or previous match: of the bar's text while
// it is open, else of the last text found (F3), saying where it is.
func (q *QueryPane) findAgain(forward bool) {
	t, text := q.current(), q.lastFind
	if q.find != nil {
		t, text = q.find.tab, q.find.text
		q.find.prefilled = false
	}
	if t == nil || text == "" {
		return
	}
	if !t.ed.Find(text, forward) {
		if q.find == nil {
			q.notice = mutedStyle.Render(strconv.Quote(text) + ": no match")
		}
		return
	}
	if q.find == nil {
		i, n := t.ed.Matches(text)
		q.notice = mutedStyle.Render(strconv.Quote(text) + ": " + strconv.Itoa(i) + " of " + strconv.Itoa(n))
	}
}

// findBar draws the bar: the label, the text and where the selection is
// among the matches.
func (q *QueryPane) findBar() string {
	f := q.find
	text := textStyle.Render(f.text)
	if f.prefilled {
		text = onSelection(textStyle).Render(f.text)
	}
	bar := accentStyle.Render(findLabel) + text
	i, n := f.tab.ed.Matches(f.text)
	switch {
	case f.text == "":
		bar += mutedStyle.Italic(true).Render("type to find, ignoring case")
	case n == 0:
		bar += errorStyle.Render("  no match")
	case i == 0:
		bar += mutedStyle.Render("  " + strconv.Itoa(n) + " matches")
	default:
		bar += mutedStyle.Render("  " + strconv.Itoa(i) + " of " + strconv.Itoa(n))
	}
	bar = ansi.Truncate(bar, q.width, "…")
	if pad := q.width - lipgloss.Width(bar); pad > 0 {
		bar += strings.Repeat(" ", pad)
	}
	return bar
}

// findCursor is where the terminal cursor goes in the bar: after the text.
func (q *QueryPane) findCursor() (x, y int) {
	return min(lipgloss.Width(findLabel+q.find.text), max(q.width-1, 0)), q.height - 1
}
