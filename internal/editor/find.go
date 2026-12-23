package editor

import (
	"slices"
	"strings"
	"unicode"
)

// Finding text: matches ignore case and stay within a line. Highlight
// marks every match of a text. Find and FindFrom move the cursor to the
// start of a match and show that match as found, drawn like a selection
// until the cursor moves or the text changes. It is not selected: the
// run key, which runs the selection, must not run a fragment of a
// statement just because it was found.

// fold lower-cases each rune; one rune stays one rune, so columns in the
// folded text are columns in the buffer.
func fold(rs []rune) []rune {
	out := make([]rune, len(rs))
	for i, r := range rs {
		out[i] = unicode.ToLower(r)
	}
	return out
}

// findText is text as a search pattern: its first line, folded.
func findText(text string) []rune {
	text, _, _ = strings.Cut(text, "\n")
	return fold([]rune(strings.TrimSuffix(text, "\r")))
}

// matchStarts lists where pattern starts, row by row, in order.
func (m *Model) matchStarts(pattern []rune) []pos {
	if len(pattern) == 0 {
		return nil
	}
	var out []pos
	for row, line := range m.lines {
		folded := fold(line)
		for col := 0; col+len(pattern) <= len(folded); col++ {
			if equalRunes(folded[col:col+len(pattern)], pattern) {
				out = append(out, pos{row, col})
			}
		}
	}
	return out
}

func equalRunes(a, b []rune) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Highlight marks every match of text; "" removes the marks.
func (m *Model) Highlight(text string) {
	m.highlight = findText(text)
	m.marksVersion = -1
}

// marksFor is the columns of row that are part of a highlighted match.
func (m *Model) marksFor(row int) []bool {
	if len(m.highlight) == 0 {
		return nil
	}
	if m.marksVersion != m.version {
		m.marks = map[int][]bool{}
		for _, p := range m.matchStarts(m.highlight) {
			mk := m.marks[p.row]
			if mk == nil {
				mk = make([]bool, len(m.lines[p.row]))
				m.marks[p.row] = mk
			}
			for c := p.col; c < p.col+len(m.highlight); c++ {
				mk[c] = true
			}
		}
		m.marksVersion = m.version
	}
	return m.marks[row]
}

// Find goes to the next match of text after the cursor (forward), or the
// previous one before it, wrapping around the buffer. A match that starts
// at the cursor counts as next unless it is the one already found. It
// reports whether text occurs at all.
func (m *Model) Find(text string, forward bool) bool {
	pattern := findText(text)
	starts := m.matchStarts(pattern)
	if len(starts) == 0 {
		return false
	}
	_, _, onFound := m.found()
	pick := -1
	if forward {
		pick = slices.IndexFunc(starts, func(p pos) bool {
			return m.cursor.less(p) || (!onFound && p == m.cursor)
		})
		if pick < 0 {
			pick = 0
		}
	} else {
		for i, p := range slices.Backward(starts) {
			if p.less(m.cursor) {
				pick = i
				break
			}
		}
		if pick < 0 {
			pick = len(starts) - 1
		}
	}
	m.goToMatch(starts[pick], len(pattern))
	return true
}

// FindFrom goes to the first match of text at or after line and col,
// wrapping around: finding as the user types, from where they began.
func (m *Model) FindFrom(text string, line, col int) bool {
	pattern := findText(text)
	starts := m.matchStarts(pattern)
	if len(starts) == 0 {
		return false
	}
	from := pos{line, col}
	pick := starts[0]
	for _, p := range starts {
		if !p.less(from) {
			pick = p
			break
		}
	}
	m.goToMatch(pick, len(pattern))
	return true
}

// Matches counts the matches of text, and gives the 1-based number of
// the one found: 0 when the cursor is not on a found match.
func (m *Model) Matches(text string) (index, total int) {
	pattern := findText(text)
	starts := m.matchStarts(pattern)
	if p, n, ok := m.found(); ok && n == len(pattern) {
		index = slices.Index(starts, p) + 1
	}
	return index, len(starts)
}

// goToMatch puts the cursor at p, clears the selection and marks the n
// runes from p as found.
func (m *Model) goToMatch(p pos, n int) {
	m.anchor = nil
	m.cursor = p
	m.goal, m.last = -1, editNone
	m.foundAt, m.foundLen, m.foundVersion = p, n, m.version
	m.scroll()
}

// found is the match Find went to, while the cursor is still on it and
// the text unchanged.
func (m *Model) found() (p pos, n int, ok bool) {
	ok = m.foundLen > 0 && m.foundVersion == m.version && m.cursor == m.foundAt && m.anchor == nil
	return m.foundAt, m.foundLen, ok
}
