package editor

import (
	"errors"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Finding and replacing text. A Query is compiled once into a Pattern;
// Highlight marks its matches, Find and FindFrom go to one. Matches stay
// within a line. The match gone to is shown as found, drawn like a
// selection until the cursor moves or the text changes. It is not
// selected: the run key, which runs the selection, must not run a
// fragment of a statement just because it was found.

// Query is what to find, and how.
type Query struct {
	Text  string
	Case  bool // match case
	Word  bool // whole words only
	Regex bool // Text is a regular expression (Go syntax)
}

// Pattern is a compiled Query.
type Pattern struct {
	re          *regexp.Regexp
	word, regex bool
}

// match is one match: its columns, and the byte offsets of it and its
// groups in the line, as regexp gives them.
type match struct {
	pos
	end int
	sub []int
}

// Compile prepares a query. The error, for a bad regular expression, is
// short enough to show in a status line. An empty text gives nil, which
// matches nothing.
func Compile(q Query) (*Pattern, error) {
	if q.Text == "" {
		return nil, nil
	}
	expr := q.Text
	if !q.Regex {
		expr = regexp.QuoteMeta(expr)
	}
	// On its own first, so that an error speaks of what the user typed.
	re, err := regexp.Compile(expr)
	if err != nil {
		if se, ok := errors.AsType[*syntax.Error](err); ok {
			return nil, errors.New(se.Code.String() + ": " + se.Expr)
		}
		return nil, err
	}
	if !q.Case {
		if re, err = regexp.Compile("(?i)" + expr); err != nil {
			return nil, err
		}
	}
	return &Pattern{re: re, word: q.Word, regex: q.Regex}, nil
}

// inLine is the matches in one line, leaving out empty ones.
func (p *Pattern) inLine(row int, line []rune) []match {
	s := string(line)
	var out []match
	col, at := 0, 0 // the column of byte offset at
	for _, sub := range p.re.FindAllStringSubmatchIndex(s, -1) {
		if sub[0] == sub[1] {
			continue
		}
		col += utf8.RuneCountInString(s[at:sub[0]])
		start := col
		col += utf8.RuneCountInString(s[sub[0]:sub[1]])
		at = sub[1]
		if p.word && !wholeWord(line, start, col) {
			continue
		}
		out = append(out, match{pos{row, start}, col, sub})
	}
	return out
}

// wholeWord reports whether neither end of a match cuts through a word.
func wholeWord(line []rune, start, end int) bool {
	cut := func(i int) bool { return i > 0 && i < len(line) && isWord(line[i-1]) && isWord(line[i]) }
	return !cut(start) && !cut(end)
}

var templateRef = regexp.MustCompile(`\$(?:\$|&|\d+|\{\w+\})|\\[nt\\]`)

// expand is what replaces mt in line. A regular expression's replacement
// may use $1 or ${name} for a group, $& for the match, $$ for a dollar
// sign, and \n, \t and \\. Anything else, such as a reference to a group
// that does not exist, stays as written.
func (p *Pattern) expand(line []rune, mt match, with string) string {
	if !p.regex {
		return with
	}
	s := string(line)
	return templateRef.ReplaceAllStringFunc(with, func(ref string) string {
		switch ref {
		case "$$":
			return "$"
		case "$&":
			return s[mt.sub[0]:mt.sub[1]]
		case `\n`:
			return "\n"
		case `\t`:
			return "\t"
		case `\\`:
			return `\`
		}
		name := strings.Trim(ref, "${}")
		n, err := strconv.Atoi(name)
		if err != nil {
			n = p.re.SubexpIndex(name)
		}
		if n < 0 || n > p.re.NumSubexp() {
			return ref
		}
		if mt.sub[2*n] < 0 {
			return "" // the group took no part in the match
		}
		return s[mt.sub[2*n]:mt.sub[2*n+1]]
	})
}

// matches lists p's matches in order. The latest list is kept: drawing
// and counting ask for it again and again.
func (m *Model) matches(p *Pattern) []match {
	if p == nil {
		return nil
	}
	if m.matchesOf != p || m.matchesVersion != m.version {
		m.matchList = nil
		for row, line := range m.lines {
			m.matchList = append(m.matchList, p.inLine(row, line)...)
		}
		m.matchesOf, m.matchesVersion = p, m.version
	}
	return m.matchList
}

// Highlight marks every match of p; nil removes the marks.
func (m *Model) Highlight(p *Pattern) {
	m.highlight = p
	m.marksVersion = -1
}

// marksFor is the columns of row that are part of a highlighted match.
func (m *Model) marksFor(row int) []bool {
	if m.highlight == nil {
		return nil
	}
	if m.marksVersion != m.version {
		m.marks = map[int][]bool{}
		for _, mt := range m.matches(m.highlight) {
			mk := m.marks[mt.row]
			if mk == nil {
				mk = make([]bool, len(m.lines[mt.row]))
				m.marks[mt.row] = mk
			}
			for c := mt.col; c < mt.end; c++ {
				mk[c] = true
			}
		}
		m.marksVersion = m.version
	}
	return m.marks[row]
}

// at is where finding goes on from: the start of the selection, or else
// the cursor; and which of the matches is exactly there, selected or
// found, or -1.
func (m *Model) at(ms []match) (from pos, current int) {
	from, end := m.cursor, -1
	if a, b, ok := m.selection(); ok {
		from = a
		if a.row == b.row {
			end = b.col
		}
	} else if p, n, ok := m.found(); ok {
		end = p.col + n
	}
	return from, slices.IndexFunc(ms, func(mt match) bool { return mt.pos == from && mt.end == end })
}

// Find goes to the next match of p after the cursor (forward), or the
// previous one before it, wrapping around the buffer. A match that starts
// at the cursor counts as next unless it is the one already found or
// selected. It reports whether there is any match.
func (m *Model) Find(p *Pattern, forward bool) bool {
	ms := m.matches(p)
	if len(ms) == 0 {
		return false
	}
	from, current := m.at(ms)
	pick := -1
	if forward {
		pick = slices.IndexFunc(ms, func(mt match) bool {
			return from.less(mt.pos) || (current < 0 && mt.pos == from)
		})
		pick = max(pick, 0)
	} else {
		pick = len(ms) - 1
		for i, mt := range slices.Backward(ms) {
			if mt.less(from) {
				pick = i
				break
			}
		}
	}
	m.goToMatch(ms[pick])
	return true
}

// FindFrom goes to the first match of p at or after a mark, wrapping
// around: finding as the user types, from where they began.
func (m *Model) FindFrom(p *Pattern, from Mark) bool {
	ms := m.matches(p)
	if len(ms) == 0 {
		return false
	}
	start := from.cursor
	if from.anchor != nil && from.anchor.less(start) {
		start = *from.anchor
	}
	pick := slices.IndexFunc(ms, func(mt match) bool { return !mt.less(start) })
	m.goToMatch(ms[max(pick, 0)])
	return true
}

// Matches counts the matches of p, and gives the 1-based number of the
// one found or selected, or 0.
func (m *Model) Matches(p *Pattern) (index, total int) {
	ms := m.matches(p)
	_, current := m.at(ms)
	return current + 1, len(ms)
}

// Replace replaces the match found or selected and goes to the next one.
// When the cursor is on no match it only goes to the next, so nothing
// changes that was not shown first. It reports whether it replaced.
func (m *Model) Replace(p *Pattern, with string) bool {
	ms := m.matches(p)
	_, current := m.at(ms)
	if current < 0 || m.ReadOnly {
		m.Find(p, true)
		return false
	}
	mt := ms[current]
	text := p.expand(m.lines[mt.row], mt, with)
	m.checkpoint(editOther)
	m.anchor = nil
	m.deleteRange(mt.pos, pos{mt.row, mt.end})
	m.insert(text)
	m.last, m.goal = editNone, -1
	if !m.Find(p, true) {
		m.scroll()
	}
	return true
}

// ReplaceAll replaces every match as one edit, which undo reverts, and
// returns how many there were. The cursor stays on its line.
func (m *Model) ReplaceAll(p *Pattern, with string) int {
	ms := m.matches(p)
	if len(ms) == 0 || m.ReadOnly {
		return 0
	}
	m.checkpoint(editOther)
	cursor := m.cursor
	var lines [][]rune
	i := 0
	for row, line := range m.lines {
		if row == m.cursor.row {
			cursor.row = len(lines)
		}
		var b strings.Builder
		col := 0
		for ; i < len(ms) && ms[i].row == row; i++ {
			b.WriteString(string(line[col:ms[i].col]))
			b.WriteString(p.expand(line, ms[i], with))
			col = ms[i].end
		}
		b.WriteString(string(line[col:]))
		for l := range strings.SplitSeq(b.String(), "\n") {
			lines = append(lines, []rune(l))
		}
	}
	m.lines = lines
	m.version++
	m.last, m.goal = editNone, -1
	m.SetCursorPosition(cursor.row, cursor.col)
	return len(ms)
}

// goToMatch puts the cursor at the start of mt, clears the selection and
// shows mt as found.
func (m *Model) goToMatch(mt match) {
	m.anchor = nil
	m.cursor = mt.pos
	m.goal, m.last = -1, editNone
	m.foundAt, m.foundLen, m.foundVersion = mt.pos, mt.end-mt.col, m.version
	m.scroll()
}

// found is the match Find went to, while the cursor is still on it and
// the text unchanged.
func (m *Model) found() (p pos, n int, ok bool) {
	ok = m.foundLen > 0 && m.foundVersion == m.version && m.cursor == m.foundAt && m.anchor == nil
	return m.foundAt, m.foundLen, ok
}

// Mark remembers the cursor and the selection.
type Mark struct {
	cursor pos
	anchor *pos
}

func (m *Model) Mark() Mark {
	k := Mark{cursor: m.cursor}
	if a, b, ok := m.selection(); ok {
		k.anchor = &a
		if m.cursor == a {
			k.anchor = &b
		}
	}
	return k
}

// Restore puts the cursor and the selection back, clamped to the buffer.
func (m *Model) Restore(k Mark) {
	var anchor *pos
	if k.anchor != nil {
		m.SetCursorPosition(k.anchor.row, k.anchor.col)
		a := m.cursor
		anchor = &a
	}
	m.SetCursorPosition(k.cursor.row, k.cursor.col)
	m.anchor = anchor
	m.goal, m.last, m.foundLen = -1, editNone, 0
}
