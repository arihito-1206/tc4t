package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

type fitUI struct {
	result       fitResult
	day, undoDay string
	undo         fitChanges
	offset       int
}

func (m *terminal) runFitCommand(cmd string, args []string) {
	if len(args) != 0 || m.commandReturn != "" {
		m.notice = fmt.Sprintf("Use :%s without arguments from the task view.", cmd)
		return
	}
	anchorID := ""
	if t := m.target(); t != nil {
		anchorID = t.ID
	}
	switch cmd {
	case "fit":
		s, result, err := m.app.autoFit(context.Background(), m.day, m.now)
		if err != nil {
			m.notice = err.Error()
			return
		}
		m.data, m.fit.result, m.fit.day = s, result, m.day
		if result.moved > 0 || len(result.transfers) > 0 {
			m.fit.undo, m.fit.undoDay = result.fitChanges, m.day
		}
		m.notice = fitSummary(result)
		if len(result.warnings) > 0 || len(result.capacity) > 0 || result.partial {
			m.notice += " · :fit-report"
		}
	case "fit-undo":
		if m.fit.undoDay != m.day {
			m.notice = "No Auto Fit to undo for this day."
			return
		}
		s, changed, err := m.app.undoFit(context.Background(), m.day, m.now, m.fit.undo)
		if err != nil {
			m.notice = err.Error()
			return
		}
		s.fill(m.day)
		m.data, m.fit = s, fitUI{}
		m.notice = "Auto Fit undone."
		if !changed {
			m.notice = "No Auto Fit changes remain."
		}
	case "fit-report":
		if m.fit.day == "" {
			m.notice = "Run :fit to see the Auto Fit report."
			return
		}
		m.mode, m.input, m.inputCursor, m.commandReturn, m.notice = modeFitReport, "", 0, "", ""
		m.fit.offset = 0
		return
	}
	m.mode, m.input, m.inputCursor, m.commandReturn = "", "", 0, ""
	if m.list {
		m.selectTask(anchorID)
		m.scroll()
	}
}

func fitSummary(result fitResult) string {
	var changes []string
	if len(result.transfers) > 0 {
		changes = append(changes, fmt.Sprintf("%d moved to current section", len(result.transfers)))
	}
	if result.moved > 0 {
		changes = append(changes, fmt.Sprintf("%d rows reordered", result.moved))
	}
	if len(changes) == 0 {
		changes = append(changes, "order unchanged")
	}
	return fmt.Sprintf("Auto Fit: %s · %d schedule warnings", strings.Join(changes, " · "), len(result.warnings))
}

func (m *terminal) fitReportKey(key string) {
	switch key {
	case "esc", "q":
		m.mode = ""
	case "j", "down":
		width := m.width
		if width == 0 {
			width = 80
		}
		m.fit.offset = min(m.fit.offset+1, max(0, len(m.fitReportLines(width))-m.helpRows()))
	case "k", "up":
		m.fit.offset = max(0, m.fit.offset-1)
	}
}

func (m terminal) fitReportLines(width int) []string {
	result := m.fit.result
	lines := []string{fitSummary(result), fmt.Sprintf("%d pending tasks with no estimate", result.unestimated)}
	if result.partial {
		lines = append(lines, "? Timing omits work with unknown remaining duration.")
	}
	lines = append(lines, result.warnings...)
	lines = append(lines, result.capacity...)
	var wrapped []string
	for _, line := range lines {
		wrapped = append(wrapped, strings.Split(ansi.Hardwrap(terminalText(line, false), max(1, width), true), "\n")...)
	}
	return wrapped
}

func (m terminal) renderFitReport(width int) string {
	lines := m.fitReportLines(width)
	rows := m.helpRows()
	start := min(m.fit.offset, max(0, len(lines)-rows))
	result := []string{ansi.Truncate("Auto Fit · "+m.fit.day, width, "…")}
	result = append(result, lines[start:min(len(lines), start+rows)]...)
	result = append(result, ansi.Truncate("↑/↓ scroll · Esc close", width, "…"))
	return strings.Join(result, "\n")
}
