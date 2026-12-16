package main

import (
	"context"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type bulkEditor struct {
	editor  textarea.Model
	target  bulkDestination
	drafts  []bulkDraft
	preview bulkPlan
	offset  int
}

func (m *terminal) openBulk() tea.Cmd {
	target := bulkDestination{day: m.day, sectionID: m.sectionID}
	if m.list {
		if t := m.target(); t != nil {
			target.anchorID = t.ID
		}
	}
	editor := textarea.New()
	editor.Prompt, editor.CharLimit, editor.MaxHeight, editor.MaxWidth = "", 0, 0, 0
	editor.SetVirtualCursor(false)
	editor.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("shift+enter", "ctrl+n"))
	m.bulk = bulkEditor{editor: editor, target: target}
	m.mode, m.commandReturn, m.input, m.inputCursor, m.notice = modeBulk, "", "", 0, ""
	m.layoutBulk()
	return m.bulk.editor.Focus()
}

func (m *terminal) layoutBulk() {
	width, height := m.width, m.height
	if width == 0 {
		width = 80
	}
	if height == 0 {
		height = 24
	}
	m.bulk.editor.SetWidth(max(1, width))
	m.bulk.editor.SetHeight(max(1, height-8))
}

func (m terminal) updateBulk(msg tea.Msg) (tea.Model, tea.Cmd) {
	b := &m.bulk
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "esc":
			m.notice = ""
			if b.drafts != nil {
				b.drafts, b.preview, b.offset = nil, bulkPlan{}, 0
				cmd := b.editor.Focus()
				return m, cmd
			}
			m.mode, m.bulk = "", bulkEditor{}
			return m, nil
		case "enter":
			ctx := context.Background()
			if b.drafts == nil {
				drafts, err := parseBulk(b.editor.Value())
				if err != nil {
					m.notice = err.Error()
					return m, nil
				}
				s, err := m.app.execute(ctx, b.target.day, "status", nil, m.now)
				if err != nil {
					m.notice = err.Error()
					return m, nil
				}
				plan, _, err := planBulk(s, b.target, drafts, m.app.sections, m.now)
				if err != nil {
					m.notice = err.Error()
					return m, nil
				}
				b.drafts, b.preview, b.offset, m.notice = drafts, plan, 0, ""
				b.editor.Blur()
				return m, nil
			}
			s, err := m.app.registerBulk(ctx, b.target, b.drafts, b.preview, m.now)
			if err != nil {
				m.notice = err.Error()
				b.drafts, b.preview, b.offset = nil, bulkPlan{}, 0
				cmd := b.editor.Focus()
				return m, cmd
			}
			m.notice = fmt.Sprintf("Added %d tasks to %s.", len(b.drafts), b.target.day)
			if m.day != b.target.day {
				s.fill(m.day)
			}
			anchorID := b.target.anchorID
			m.data, m.mode, m.bulk = s, "", bulkEditor{}
			m.selectTask(anchorID)
			m.scroll()
			return m, nil
		}
		if b.drafts != nil {
			switch k.String() {
			case "j", "down":
				b.offset = min(len(b.drafts)-1, b.offset+1)
			case "k", "up":
				b.offset = max(0, b.offset-1)
			}
			return m, nil
		}
	}
	if b.drafts != nil {
		return m, nil
	}
	if paste, ok := msg.(tea.PasteMsg); ok {
		paste.Content = strings.ReplaceAll(paste.Content, "\r\n", "\n")
		msg = paste
	}
	var cmd tea.Cmd
	b.editor, cmd = b.editor.Update(msg)
	return m, cmd
}

func (m terminal) renderBulk(width int) (string, *tea.Cursor) {
	b := m.bulk
	lines := []string{"Bulk entry · " + b.target.day}
	var cursor *tea.Cursor
	if b.drafts == nil {
		lines = append(lines,
			"Enter preview · Shift+Enter / Ctrl+N new line · Esc cancel",
			"Examples · one task per line",
			"  1000-1015 Daily Scrum",
			"  1330 30 1on1",
			"  30 Review PR",
			"  Read a book",
		)
		cursor = b.editor.Cursor()
		if cursor != nil {
			cursor.Position.Y += len(lines)
			cursor.Shape = tea.CursorBar
		}
		lines = append(lines, b.editor.View())
	} else {
		lines = append(lines, fmt.Sprintf("%d tasks · %d existing fixed rows reorder", len(b.drafts), b.preview.reordered))
		lines = append(lines, "Enter add · Esc edit · ↑/↓ scroll")
		height := m.height
		if height == 0 {
			height = 24
		}
		for _, entry := range b.preview.entries[b.offset:] {
			start := "—"
			if entry.start != "" {
				start = "@" + entry.start
			}
			destination := "Unassigned"
			if len(m.app.sections) == 0 {
				destination = "Full day"
			} else if sec, ok := sectionByID(m.app.sections, entry.sectionID); ok {
				destination = sec.Name
			}
			lines = append(lines, fmt.Sprintf("%d  %s", entry.line, terminalText(entry.title, false)),
				fmt.Sprintf("   %s · %s · %s", start, estimateLabel(entry.minutes), destination))
			if entry.duplicate {
				lines = append(lines, "   ! Possible duplicate")
			}
			if len(lines) >= height-2 {
				break
			}
		}
	}
	if m.notice != "" {
		lines = append(lines, terminalText(m.notice, false))
	}
	for i, line := range lines {
		// The textarea has already wrapped its contents to the terminal width.
		if !strings.Contains(line, "\n") {
			lines[i] = ansi.Truncate(line, max(1, width), "…")
		}
	}
	return strings.Join(lines, "\n"), cursor
}
