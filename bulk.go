package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type bulkDraft struct {
	line         int
	title, start string
	minutes      *float64
}

var bulkTimeRange = regexp.MustCompile(`^[0-9]+-[0-9]+$|^[0-9]{4}-|^[0-9]{1,2}:[0-9]{2}`)
var bulkFourDigits = regexp.MustCompile(`^[0-9]{4}$`)
var bulkDigits = regexp.MustCompile(`^[0-9]+$`)

func parseBulk(input string) ([]bulkDraft, error) {
	var drafts []bulkDraft
	for i, line := range strings.Split(strings.ReplaceAll(input, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		draft, err := parseBulkLine(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		draft.line = i + 1
		drafts = append(drafts, draft)
	}
	if len(drafts) == 0 {
		return nil, errors.New("enter at least one task")
	}
	return drafts, nil
}

func bulkWord(line string) (string, string) {
	if i := strings.IndexFunc(line, unicode.IsSpace); i >= 0 {
		return line[:i], strings.TrimSpace(line[i:])
	}
	return line, ""
}

func parseBulkLine(line string) (bulkDraft, error) {
	if strings.HasPrefix(line, "\"") {
		title, err := strconv.Unquote(line)
		if err != nil {
			return bulkDraft{}, errors.New("use double quotes around the entire task name")
		}
		return bulkTitle(bulkDraft{}, title)
	}
	first, rest := bulkWord(line)
	second, title := bulkWord(rest)
	draft := bulkDraft{}
	switch {
	case bulkTimeRange.MatchString(first):
		start, end, _ := strings.Cut(first, "-")
		at, err := parseScheduledStart(start)
		if err != nil || at == "" {
			return draft, errors.New("invalid start time (use HHMM)")
		}
		finish := "24:00"
		if end != "2400" {
			finish, err = parseScheduledStart(end)
		}
		if err != nil || finish == "" {
			return draft, errors.New("invalid end time (use HHMM)")
		}
		if finish <= at {
			return draft, errors.New("end time must be after start time on the same day")
		}
		draft.start, draft.minutes = at, new(float64(sectionMinute(finish)-sectionMinute(at)))
		return bulkTitle(draft, rest)
	case bulkFourDigits.MatchString(first) && looksLikeEstimate(second):
		at, err := parseScheduledStart(first)
		if err != nil {
			return draft, err
		}
		draft.start = at
		first, rest = second, title
	case !looksLikeEstimate(first):
		return bulkTitle(draft, line)
	}
	if !bulkDigits.MatchString(first) {
		return draft, errors.New("estimate must be a whole number from 0 to 1440")
	}
	estimate, err := minutes(first)
	if err != nil {
		return draft, err
	}
	draft.minutes = estimate
	return bulkTitle(draft, rest)
}

func bulkTitle(draft bulkDraft, title string) (bulkDraft, error) {
	if strings.TrimSpace(title) == "" {
		return draft, errors.New("missing task name")
	}
	if strings.ContainsFunc(title, func(r rune) bool { return unicode.IsControl(r) && r != '\t' }) {
		return draft, errors.New("task name contains a control character")
	}
	draft.title = title
	return draft, nil
}

type bulkDestination struct {
	day, sectionID, anchorID string
}

type bulkEntry struct {
	bulkDraft
	sectionID string
	duplicate bool
}

type bulkPlan struct {
	entries     []bulkEntry
	fixedOrder  []string
	anchorState string
	reordered   int
}

type bulkAppointment struct{ title, start string }

func planBulk(s *state, target bulkDestination, drafts []bulkDraft, sections []section, now time.Time) (bulkPlan, *task, error) {
	rows := s.rows(target.day)
	var anchor *task
	sectionID := target.sectionID
	p := bulkPlan{entries: make([]bulkEntry, 0, len(drafts))}
	if target.anchorID != "" {
		index := slices.IndexFunc(rows, func(t *task) bool { return t.ID == target.anchorID })
		if index < 0 {
			return p, nil, errors.New("the selected task is no longer available; reopen :bulk")
		}
		anchor = rows[index]
		sectionID, p.anchorState = taskSection(anchor, sections, now), anchor.State
	} else if sectionID == "" && target.day == now.Format(dateLayout) {
		current, _ := sectionAt(sections, now)
		sectionID = current.ID
	}
	seen := make(map[bulkAppointment]bool)
	for _, t := range rows {
		if t.ScheduledStart != "" {
			seen[bulkAppointment{t.Title, t.ScheduledStart}] = true
		}
	}
	fixedSections := make(map[string]bool)
	for _, draft := range drafts {
		entry := bulkEntry{bulkDraft: draft, sectionID: sectionID}
		if draft.start != "" {
			sec, _ := sectionAtClock(sections, draft.start)
			entry.sectionID = sec.ID
			fixedSections[sec.ID] = true
			key := bulkAppointment{draft.title, draft.start}
			entry.duplicate = seen[key]
			seen[key] = true
		}
		p.entries = append(p.entries, entry)
	}
	for _, t := range rows {
		if t.State == "pending" && t.ScheduledStart != "" && fixedSections[taskSection(t, sections, now)] {
			p.fixedOrder = append(p.fixedOrder, t.ID)
		}
	}
	for id := range fixedSections {
		slots, fixed := bulkFixedSlots(s.Tasks, target.day, id, sections, now)
		slices.SortStableFunc(fixed, compareBulkStart)
		for i, at := range slots {
			if s.Tasks[at] != fixed[i] {
				p.reordered++
			}
		}
	}
	return p, anchor, nil
}

func compareBulkStart(a, b *task) int {
	return strings.Compare(a.ScheduledStart, b.ScheduledStart)
}

func bulkFixedSlots(tasks []*task, day, sectionID string, sections []section, now time.Time) ([]int, []*task) {
	var slots []int
	var fixed []*task
	for i, t := range tasks {
		if t.Day == day && !t.Deleted && t.State == "pending" && t.ScheduledStart != "" && taskSection(t, sections, now) == sectionID {
			slots, fixed = append(slots, i), append(fixed, t)
		}
	}
	return slots, fixed
}

func (a application) registerBulk(ctx context.Context, target bulkDestination, drafts []bulkDraft, expected bulkPlan, now time.Time) (*state, error) {
	return a.store.update(ctx, func(s *state) error {
		s.fill(target.day)
		plan, anchor, err := planBulk(s, target, drafts, a.sections, now)
		if err != nil {
			return err
		}
		if !slices.Equal(plan.entries, expected.entries) || !slices.Equal(plan.fixedOrder, expected.fixedOrder) ||
			plan.anchorState != expected.anchorState || plan.reordered != expected.reordered {
			return errors.New("task placement or duplicate warnings changed; preview again")
		}
		var ordinary, appointments []*task
		for _, entry := range plan.entries {
			t := &task{ID: identifier(), Day: target.day, Title: entry.title, Minutes: entry.minutes, ScheduledStart: entry.start,
				SectionID: entry.sectionID, State: "pending", Sessions: []session{}}
			if t.ScheduledStart == "" {
				ordinary = append(ordinary, t)
			} else {
				appointments = append(appointments, t)
			}
		}
		s.insertAfter(anchor, ordinary)
		sorted := make(map[string]bool)
		for _, t := range appointments {
			slots, fixed := bulkFixedSlots(s.Tasks, target.day, t.SectionID, a.sections, now)
			if !sorted[t.SectionID] {
				slices.SortStableFunc(fixed, compareBulkStart)
				for i, slot := range slots {
					s.Tasks[slot] = fixed[i]
				}
				sorted[t.SectionID] = true
			}
			at := len(s.Tasks)
			if len(slots) > 0 {
				at = slots[len(slots)-1] + 1
				for i, existing := range fixed {
					if existing.ScheduledStart > t.ScheduledStart {
						at = slots[i]
						break
					}
				}
			}
			s.Tasks = slices.Insert(s.Tasks, at, t)
		}
		return nil
	})
}
