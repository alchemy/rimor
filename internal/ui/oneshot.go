package ui

import (
	"context"
	"database/sql"

	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"

	tea "charm.land/bubbletea/v2"

	"rimor.dev/internal/db"
)

// A one-shot session: rimor started on a connection from the command line
// (rimor postgres://me@host/erp). The connection is first in the explorer
// and the one tab runs on it; nothing about it is saved, and the session
// file is neither read nor written, so the usual tabs are there next time.

// dacConnectedMsg brings the result of opening the single session of a
// one-shot SQL Server Dedicated Administrator Connection.
type dacConnectedMsg struct {
	conn    *connection
	tab     *tab
	session *sql.Conn
	err     error
}

// WithTemporary adds the command line's connection, opens it, and points
// the tab at it.
func (m Model) WithTemporary(cfg db.Config) Model {
	if cfg.DAC {
		conn := m.explorer.AddTemporaryDAC(cfg)
		conn.askPassword = !db.HasPassword(cfg.Driver, cfg.DSN)
		conn.bareDSN = cfg.DSN
		t := m.query.current()
		if t != nil {
			t.setContext(queryContext{conn: conn})
		}
		m.setFocus(focusQuery)
		m.query.notice = mutedStyle.Render("Connecting via DAC…")
		m.startup = append(m.startup, m.connectDAC(conn, t))
		return m
	}
	conn, cmd := m.explorer.AddTemporary(cfg)
	conn.askPassword = !db.HasPassword(cfg.Driver, cfg.DSN) && cfg.Driver != db.SQLite
	conn.bareDSN = cfg.DSN
	if t := m.query.current(); t != nil {
		t.setContext(queryContext{conn: conn})
	}
	m.setFocus(focusQuery)
	m.startup = append(m.startup, cmd)
	return m
}

// connectDAC opens the single session allowed on a Dedicated Administrator
// Connection, bypassing the explorer so no second connection is ever opened.
func (m *Model) connectDAC(conn *connection, t *tab) tea.Cmd {
	pool := conn.pool
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		s, err := pool.Session(ctx, "")
		return dacConnectedMsg{conn: conn, tab: t, session: s, err: err}
	}
}

func (m *Model) dacConnected(msg dacConnectedMsg) tea.Cmd {
	if msg.err != nil {
		m.query.notice = errorStyle.Render("DAC: " + firstLine(db.Describe(msg.err).Message))
		if msg.conn.temporary && msg.conn.askPassword && db.IsAuthError(msg.err) && m.modal == nil {
			return m.openPasswordPrompt(msg.conn)
		}
		return nil
	}
	if msg.tab == nil || msg.tab.closed || msg.tab.ctx.conn != msg.conn {
		go msg.conn.pool.Release(msg.session)
		return nil
	}
	msg.tab.dropSession()
	msg.tab.session = msg.session
	msg.tab.sessionCtx = msg.tab.ctx
	m.query.notice = okStyle.Render("Connected via DAC") + mutedStyle.Render(" · one connection only; use USE to switch databases")
	return nil
}

// askPasswordIfRefused opens the password dialog when the server refused
// a temporary connection that came without a password.
func (m *Model) askPasswordIfRefused(msg loadedMsg) tea.Cmd {
	n := msg.node
	if !n.root || !n.conn.temporary || !n.conn.askPassword || !db.IsAuthError(msg.err) || m.modal != nil {
		return nil
	}
	return m.openPasswordPrompt(n.conn)
}

func (m *Model) openPasswordPrompt(conn *connection) tea.Cmd {
	p := newPasswordPrompt(conn, m.dialogWidth())
	if db.HasPassword(conn.cfg().Driver, conn.cfg().DSN) {
		p.note = "That password was refused."
	}
	m.modal = p
	return p.input.Focus()
}

// passwordChosenMsg brings the password typed for a temporary connection.
type passwordChosenMsg struct {
	conn     *connection
	password string
}

// usePassword connects again with the password, which stays in memory.
func (m *Model) usePassword(msg passwordChosenMsg) tea.Cmd {
	m.modal = nil
	conn := msg.conn
	cfg := conn.cfg()
	cfg.DSN = db.WithPassword(cfg.Driver, conn.bareDSN, msg.password)
	m.query.StopConnection(conn)
	if cfg.DAC {
		for _, t := range m.query.tabsOn(conn) {
			t.dropSession()
		}
		conn.setConfig(cfg)
		t := m.query.dacTab(conn)
		if t == nil {
			t = m.query.current()
		}
		m.query.notice = mutedStyle.Render("Connecting via DAC…")
		return m.connectDAC(conn, t)
	}
	conn.setConfig(cfg)
	if r := m.explorer.rootOf(conn); r != nil {
		r.reset()
		return m.explorer.load(r)
	}
	return nil
}

// passwordPrompt asks for a temporary connection's password.
type passwordPrompt struct {
	conn  *connection
	input textinput.Model
	note  string
	width int
}

func newPasswordPrompt(conn *connection, maxWidth int) *passwordPrompt {
	p := &passwordPrompt{conn: conn, input: newInput()}
	p.input.EchoMode = textinput.EchoPassword
	p.input.EchoCharacter = '•'
	p.setWidth(maxWidth)
	return p
}

func (p *passwordPrompt) setWidth(maxWidth int) {
	p.width = min(60, maxWidth)
	p.input.SetWidth(p.width - 8)
}

func (p *passwordPrompt) Update(msg tea.Msg) (modal, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "esc":
			return p, closeModal
		case "enter":
			chosen := passwordChosenMsg{p.conn, p.input.Value()}
			return p, func() tea.Msg { return chosen }
		}
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return p, cmd
}

func (p *passwordPrompt) View(int) string {
	body := lipgloss.NewStyle().Padding(1, 2).Render(
		textStyle.Render("The server wants a password for ") + accentStyle.Bold(true).Render(p.conn.cfg().Name) + "\n\n" +
			accentStyle.Render("› ") + p.input.View() + "\n\n" +
			noteLine(p.note))
	pn := pane{title: "Password", footer: hints("⏎", "connect", "esc", "cancel")}
	return pn.render(body, p.width, lipgloss.Height(body)+2, true)
}

func noteLine(note string) string {
	if note != "" {
		return errorStyle.Render(note)
	}
	return mutedStyle.Render("Kept in memory only, for this session.")
}
