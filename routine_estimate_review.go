package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

type routineEstimateChange struct {
	id, title, before string
	after, count      int
}

type estimateReview struct {
	changes  []routineEstimateChange
	cursor   int
	excluded map[string]bool
}

func (s *state) routineEstimateChanges(now time.Time) []routineEstimateChange {
	var changes []routineEstimateChange
	for _, id := range s.Order {
		r, ok := s.Routines[id]
		if !ok {
			continue
		}
		average, count := s.estimateFromHistory(r.Title, id, now)
		if count == 0 || average > 1440 || (r.Minutes != nil && *r.Minutes == float64(average)) {
			continue
		}
		before := "-"
		if r.Minutes != nil {
			before = fmt.Sprintf("%gm", *r.Minutes)
		}
		changes = append(changes, routineEstimateChange{id: id, title: r.Title, before: before, after: average, count: count})
	}
	return changes
}

func (m *terminal) openEstimateReview() {
	m.mode, m.commandReturn, m.input, m.inputCursor = modeRoutines, "", "", 0
	m.review = estimateReview{changes: m.data.routineEstimateChanges(m.now), excluded: make(map[string]bool)}
	order := make(map[string]int)
	for i, id := range m.routineListFor("").rows {
		order[id] = i
	}
	slices.SortStableFunc(m.review.changes, func(a, b routineEstimateChange) int {
		return order[a.id] - order[b.id]
	})
	if len(m.review.changes) == 0 {
		m.notice = "No routine estimates to update."
		return
	}
	m.mode = modeEstimateReview
}

func (m *terminal) estimateReviewKey(key string) {
	switch key {
	case "j", "down":
		m.review.cursor = min(m.review.cursor+1, len(m.review.changes)-1)
	case "k", "up":
		m.review.cursor = max(0, m.review.cursor-1)
	case "space", " ":
		change := &m.review.changes[m.review.cursor]
		m.review.excluded[change.id] = !m.review.excluded[change.id]
	case "n", "esc":
		m.notice = "Routine estimate update canceled."
	case "y":
		changes := slices.DeleteFunc(slices.Clone(m.review.changes), func(change routineEstimateChange) bool {
			return m.review.excluded[change.id]
		})
		if len(changes) == 0 {
			return
		}
		s, err := m.app.applyRoutineEstimates(context.Background(), changes, time.Now())
		if err != nil {
			m.notice = err.Error()
		} else {
			s.fill(m.day)
			m.data = s
			m.notice = fmt.Sprintf("Updated %d routine estimates.", len(changes))
		}
	default:
		return
	}
	if key == "y" || key == "n" || key == "esc" {
		m.mode, m.review = modeRoutines, estimateReview{}
	}
}

func (m terminal) renderEstimateReview(width int) string {
	start := max(0, m.review.cursor-m.helpRows()+1)
	end := min(len(m.review.changes), start+m.helpRows())
	lines := []string{fmt.Sprintf("ROUTINE ESTIMATES  %d–%d / %d", start+1, end, len(m.review.changes))}
	for i, change := range m.review.changes[start:end] {
		cursor, check := " ", "x"
		if start+i == m.review.cursor {
			cursor = ">"
		}
		if m.review.excluded[change.id] {
			check = " "
		}
		lines = append(lines, fmt.Sprintf("%s [%s] %s → %dm (%d logs)  %s", cursor, check, change.before, change.after, change.count, terminalText(change.title, false)))
	}
	selected := 0
	for _, change := range m.review.changes {
		if !m.review.excluded[change.id] {
			selected++
		}
	}
	lines = append(lines, fmt.Sprintf("%d selected · Space toggle · y apply · n cancel · j/k move", selected))
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	return strings.Join(lines, "\n")
}
