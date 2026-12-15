package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

type routineEstimateChange struct {
	id, title, before string
	after, count      int
	excluded          bool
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
	m.estimateReview = m.data.routineEstimateChanges(m.now)
	order := make(map[string]int)
	for i, id := range m.routineListFor("").rows {
		order[id] = i
	}
	slices.SortStableFunc(m.estimateReview, func(a, b routineEstimateChange) int {
		return order[a.id] - order[b.id]
	})
	m.estimateReviewCursor = 0
	if len(m.estimateReview) == 0 {
		m.notice = "No routine estimates to update."
		return
	}
	m.mode = modeEstimateReview
}

func (m *terminal) estimateReviewKey(key string) {
	switch key {
	case "j", "down":
		m.estimateReviewCursor = min(m.estimateReviewCursor+1, len(m.estimateReview)-1)
	case "k", "up":
		m.estimateReviewCursor = max(0, m.estimateReviewCursor-1)
	case "space", " ":
		change := &m.estimateReview[m.estimateReviewCursor]
		change.excluded = !change.excluded
	case "n", "esc":
		m.notice = "Routine estimate update canceled."
	case "y":
		changes := slices.DeleteFunc(slices.Clone(m.estimateReview), func(change routineEstimateChange) bool {
			return change.excluded
		})
		if len(changes) == 0 {
			return
		}
		now := time.Now()
		s, err := m.app.store.update(context.Background(), func(s *state) error {
			current := make(map[string]routineEstimateChange)
			for _, change := range s.routineEstimateChanges(now) {
				current[change.id] = change
			}
			for _, change := range changes {
				if current[change.id] != change {
					return errors.New("routine estimates or history changed; reopen the preview")
				}
				r := s.Routines[change.id]
				value := float64(change.after)
				r.Minutes = &value
				s.Routines[change.id] = r
			}
			return nil
		})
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
		m.mode, m.estimateReview = modeRoutines, nil
	}
}

func (m terminal) renderEstimateReview(width int) string {
	start := max(0, m.estimateReviewCursor-m.helpRows()+1)
	end := min(len(m.estimateReview), start+m.helpRows())
	lines := []string{fmt.Sprintf("ROUTINE ESTIMATES  %d–%d / %d", start+1, end, len(m.estimateReview))}
	for i, change := range m.estimateReview[start:end] {
		cursor, check := " ", "x"
		if start+i == m.estimateReviewCursor {
			cursor = ">"
		}
		if change.excluded {
			check = " "
		}
		lines = append(lines, fmt.Sprintf("%s [%s] %s → %dm (%d logs)  %s", cursor, check, change.before, change.after, change.count, terminalText(change.title, false)))
	}
	selected := 0
	for _, change := range m.estimateReview {
		if !change.excluded {
			selected++
		}
	}
	lines = append(lines, fmt.Sprintf("%d selected · Space toggle · y apply · n cancel · j/k move", selected))
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	return strings.Join(lines, "\n")
}
