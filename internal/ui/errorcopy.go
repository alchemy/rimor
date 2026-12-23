package ui

import (
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	tea "charm.land/bubbletea/v2"

	"rimor.dev/internal/editor"
)

// Copying a failed query's error. The results pane draws it styled and
// cut to fit; y copies all of it as plain text, and enter opens it in a
// read-only editor where any part can be selected and copied.

// openErrorMsg asks for the error of a tab's last run in a viewer.
type openErrorMsg struct{ tab *tab }

// errorText is a run's error as plain text: the message, then the code,
// detail, hint and where in the query, each on its own line.
func errorText(r *run) string {
	e := r.err
	lines := []string{e.Message}
	if e.Code != "" {
		lines = append(lines, "Code: "+e.Code)
	}
	if e.Detail != "" {
		lines = append(lines, "Detail: "+e.Detail)
	}
	if e.Hint != "" {
		lines = append(lines, "Hint: "+e.Hint)
	}
	if line, col, ok := errorLocation(r.query, *e); ok {
		at := "Line " + strconv.Itoa(r.line+line+1)
		if col >= 0 {
			at += ", column " + strconv.Itoa(col+1)
		}
		lines = append(lines, at)
	}
	return strings.Join(lines, "\n")
}

// errorViewer shows a text, such as an error, read-only: the arrows move,
// shift selects, ctrl+c copies the selection and y all of it.
type errorViewer struct {
	text   string // as copied by y
	ed     *editor.Model
	width  int
	height int // most rows the text may take
}

// viewerChrome is the viewer's rows around the text: borders and the
// blank rows above and below.
const viewerChrome = 5

func newErrorViewer(text string, maxWidth, maxHeight int) *errorViewer {
	v := &errorViewer{text: text, ed: editor.New(editorTheme)}
	v.ed.NoLineNumbers = true
	v.ed.ReadOnly = true
	v.ed.SetLanguage(editor.Plain)
	v.ed.Focus()
	v.height = maxHeight
	v.setWidth(maxWidth)
	return v
}

// setWidth wraps the text to the viewer's width: long messages are read
// whole rather than scrolled sideways. A selection across a wrapped line
// copies a line break there; y copies the text as it is.
func (v *errorViewer) setWidth(maxWidth int) {
	v.width = min(max(84, maxWidth*4/5), maxWidth)
	inner := max(v.width-6, 10)
	var lines []string
	for l := range strings.SplitSeq(v.text, "\n") {
		lines = append(lines, strings.Split(ansi.Wrap(l, inner, " "), "\n")...)
	}
	v.ed.SetText(strings.Join(lines, "\n"))
	v.size()
}

func (v *errorViewer) setHeight(maxHeight int) {
	v.height = maxHeight
	v.size()
}

func (v *errorViewer) size() {
	limit := max(v.height*4/5-viewerChrome, 3)
	v.ed.SetSize(max(v.width-6, 10), min(max(v.ed.LineCount(), 1), limit))
}

func (v *errorViewer) Update(msg tea.Msg) (modal, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "y":
			return v, tea.Batch(tea.SetClipboard(v.text), closeModal, errorCopied)
		case "esc", "q":
			return v, closeModal
		}
	}
	return v, v.ed.Update(msg)
}

func (v *errorViewer) View(int) string {
	rows := []string{""}
	rows = append(rows, strings.Split(v.ed.View(), "\n")...)
	rows = append(rows, "")
	body := lipgloss.NewStyle().Padding(0, 2).Render(strings.Join(rows, "\n"))
	p := pane{
		title:  "Query failed",
		footer: hints("⇧ arrows", "select", "^c", "copy", "y", "copy all", "esc", "close"),
	}
	return p.render(body, v.width, lipgloss.Height(body)+2, true)
}

// showsError reports whether the results pane shows an error.
func (m *Model) showsError() bool {
	r := m.currentRun()
	return r != nil && r.err != nil && !r.messages && !r.running
}

// errorCopiedMsg tells the results pane the error was copied.
type errorCopiedMsg struct{}

func errorCopied() tea.Msg { return errorCopiedMsg{} }
