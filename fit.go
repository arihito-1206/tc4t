package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

type fitOrder struct {
	sectionID     string
	before, after []string
}

type fitTransfer struct {
	id, from, to string
}

type fitChanges struct {
	orders    []fitOrder
	transfers []fitTransfer
}

type fitResult struct {
	fitChanges
	warnings           []string
	capacity           []string
	moved, unestimated int
	partial            bool
}

type fitItem struct {
	task     *task
	at       time.Time
	duration time.Duration
	known    bool
}

type fitClock struct {
	now, cursor time.Time
	partial     bool
	occupiedBy  string
	sameStart   map[time.Time]string
}

func makeFitItem(t *task, now time.Time) fitItem {
	item := fitItem{task: t}
	if t.ScheduledStart != "" {
		item.at, _ = time.ParseInLocation(dateLayout+" 15:04", t.Day+" "+t.ScheduledStart, now.Location())
	}
	if left := formatTask(t, now).Remaining; left != nil {
		item.duration = time.Duration(*left * float64(time.Second))
		item.known = true
	}
	return item
}

// fitPlan only reads the supplied snapshot. Orders contain IDs in the original
// pending slots, so applying them won't rewrite any task fields or other days.
func fitPlan(s *state, day string, sections []section, now time.Time) fitResult {
	result := fitResult{}
	clock := fitClock{now: now, cursor: now, sameStart: make(map[time.Time]string)}
	if running := s.running(); running != nil {
		item := makeFitItem(running, now)
		clock.advance(item)
		clock.partial = clock.partial || item.duration <= 0
	}
	rows := s.rows(day)
	groups := groupSections(rows, sections, func(t *task) string { return taskSection(t, sections, now) })
	if len(sections) == 0 {
		groups.groups = []sectionGroup{{end: len(rows)}}
	}
	for _, g := range groups.groups {
		items := make([]fitItem, 0, g.end-g.start)
		order := fitOrder{sectionID: g.section.ID}
		for _, t := range groups.rows[g.start:g.end] {
			if t.State != "pending" {
				continue
			}
			item := makeFitItem(t, now)
			if !item.known {
				result.unestimated++
			}
			items = append(items, item)
			order.before = append(order.before, t.ID)
		}
		if len(items) == 0 {
			continue
		}
		order.after = clock.fitSection(items, day, g.section, &result)
		for i, id := range order.after {
			if id != order.before[i] {
				result.moved++
			}
		}
		if !slices.Equal(order.before, order.after) {
			result.orders = append(result.orders, order)
		}
		if g.section.ID != "" {
			end := fitSectionTime(day, g.section.End, now.Location())
			start := fitSectionTime(day, g.section.Start, now.Location())
			free := end.Sub(clock.cursor)
			if clock.cursor.Before(start) {
				free = end.Sub(start)
			}
			label := minutesLabel(free) + " free at end of work"
			if free < 0 {
				label = minutesLabel(-free) + " over"
			}
			if clock.partial {
				label += " ?"
			}
			result.capacity = append(result.capacity, g.section.Name+" · "+label)
		}
	}
	result.partial = clock.partial
	return result
}

func fitSectionTime(day, value string, loc *time.Location) time.Time {
	if value == "24:00" {
		midnight, _ := time.ParseInLocation(dateLayout, day, loc)
		return midnight.AddDate(0, 0, 1)
	}
	at, _ := time.ParseInLocation(dateLayout+" 15:04", day+" "+value, loc)
	return at
}

func minutesLabel(d time.Duration) string {
	if d > 0 && d < time.Minute {
		return "<1m"
	}
	return fmt.Sprintf("%dm", d/time.Minute)
}

func (c *fitClock) fitSection(items []fitItem, day string, sec section, result *fitResult) []string {
	order := make([]string, 0, len(items))
	for len(items) != 0 {
		boundary := slices.IndexFunc(items, func(item fitItem) bool {
			return item.at.IsZero() && (!item.known || item.task.ScheduledStart != "")
		})
		if boundary < 0 {
			order = c.fitSegment(order, items, day, sec, result)
			break
		}
		order = c.fitSegment(order, items[:boundary], day, sec, result)
		barrier := items[boundary]
		if barrier.task.ScheduledStart != "" {
			result.warnings = append(result.warnings, barrier.task.Title+" · invalid fixed start")
		}
		order = append(order, barrier.task.ID)
		c.advance(barrier)
		items = items[boundary+1:]
	}
	return order
}

func (c *fitClock) fitSegment(order []string, items []fitItem, day string, sec section, result *fitResult) []string {
	var fixed, ordinary []fitItem
	for _, item := range items {
		if item.at.IsZero() {
			ordinary = append(ordinary, item)
		} else {
			fixed = append(fixed, item)
		}
	}
	slices.SortStableFunc(fixed, func(a, b fitItem) int { return a.at.Compare(b.at) })
	for _, appointment := range fixed {
		// On a second pass, this gap's chosen tasks are already first in
		// ordinary, and none of the remaining tasks fit after those choices.
		for !c.cursor.After(appointment.at) {
			gap := appointment.at.Sub(c.cursor)
			index := slices.IndexFunc(ordinary, func(item fitItem) bool { return item.duration <= gap })
			if index < 0 {
				break
			}
			item := ordinary[index]
			ordinary = slices.Delete(ordinary, index, index+1)
			order = append(order, item.task.ID)
			c.advance(item)
		}
		c.scheduleFixed(appointment, day, sec, result)
		order = append(order, appointment.task.ID)
	}
	for _, item := range ordinary {
		order = append(order, item.task.ID)
		c.advance(item)
	}
	return order
}

func (c *fitClock) advance(item fitItem) {
	c.cursor = c.cursor.Add(item.duration)
	c.partial = c.partial || !item.known
	if item.duration > 0 {
		c.occupiedBy = item.task.Title
	}
}

func (c *fitClock) scheduleFixed(item fitItem, day string, sec section, result *fitResult) {
	label := "@" + item.task.ScheduledStart + " " + item.task.Title
	var issues []string
	if first, ok := c.sameStart[item.at]; ok {
		issues = append(issues, "same start as "+first)
	} else {
		c.sameStart[item.at] = item.task.Title
	}
	if c.now.After(item.at) {
		issues = append(issues, "fixed time already passed")
	}
	if late := c.cursor.Sub(item.at); late > 0 {
		delay := minutesLabel(late) + " late"
		if c.partial {
			delay += " ?"
		}
		if c.occupiedBy != "" && c.cursor.After(c.now) {
			delay += " after " + c.occupiedBy
		}
		issues = append(issues, delay)
	}
	if !item.known {
		issues = append(issues, "duration unknown")
	}
	if sec.ID != "" {
		switch {
		case item.task.ScheduledStart < sec.Start || item.task.ScheduledStart >= sec.End:
			issues = append(issues, "fixed time outside "+sec.Name)
		case item.at.Add(item.duration).After(fitSectionTime(day, sec.End, c.now.Location())):
			issues = append(issues, "extends past "+sec.Name)
		}
	}
	if len(issues) > 0 {
		result.warnings = append(result.warnings, label+" · "+strings.Join(issues, " · "))
	}
	if c.cursor.Before(item.at) {
		c.cursor = item.at
		c.occupiedBy = item.task.Title
	}
	c.advance(item)
}

func (a application) autoFit(ctx context.Context, day string, now time.Time) (*state, fitResult, error) {
	if day != now.Format(dateLayout) {
		return nil, fitResult{}, errors.New("Auto Fit is available for today")
	}
	var result fitResult
	s, err := a.store.updateIfChanged(ctx, func(s *state) (bool, error) {
		s.fill(day)
		transfers := moveFitTasksFromEndedSections(s, day, a.sections, now)
		result = fitPlan(s, day, a.sections, now)
		result.transfers = transfers
		reordered, err := applyFitOrder(s, day, a.sections, now, result.orders, false)
		return reordered || len(transfers) > 0, err
	})
	return s, result, err
}

func moveFitTasksFromEndedSections(s *state, day string, sections []section, now time.Time) []fitTransfer {
	current, ok := sectionAt(sections, now)
	if !ok {
		return nil
	}
	var transfers []fitTransfer
	for _, t := range s.Tasks {
		if t.Day != day || t.Deleted || t.State != "pending" || t.legacyPaused() || t.ScheduledStart != "" {
			continue
		}
		previous, ok := sectionByID(sections, t.SectionID)
		if ok && sectionEnded(previous, day, now) {
			transfers = append(transfers, fitTransfer{id: t.ID, from: t.SectionID, to: current.ID})
			t.SectionID = current.ID
		}
	}
	return transfers
}

func (a application) undoFit(ctx context.Context, day string, now time.Time, changes fitChanges) (*state, bool, error) {
	var changed bool
	s, err := a.store.updateIfChanged(ctx, func(s *state) (bool, error) {
		reordered, err := applyFitOrder(s, day, a.sections, now, changes.orders, true)
		if err != nil {
			return false, err
		}
		restored, err := restoreFitSections(s, day, changes.transfers)
		changed = reordered || restored
		return changed, err
	})
	return s, changed, err
}

func restoreFitSections(s *state, day string, transfers []fitTransfer) (bool, error) {
	byID := make(map[string]fitTransfer, len(transfers))
	for _, transfer := range transfers {
		byID[transfer.id] = transfer
	}
	changed := false
	for _, t := range s.Tasks {
		transfer, ok := byID[t.ID]
		if !ok || t.Deleted || t.State != "pending" || t.legacyPaused() {
			continue
		}
		if t.Day != day || t.SectionID != transfer.to {
			return false, errors.New("task placement changed since Auto Fit")
		}
		t.SectionID = transfer.from
		changed = true
	}
	return changed, nil
}

// Undo works against the current tasks, leaving other IDs in their current
// slots. Work that has since started or been removed keeps its current place.
func applyFitOrder(s *state, day string, sections []section, now time.Time, orders []fitOrder, undo bool) (bool, error) {
	changed := false
	for _, order := range orders {
		from, to := order.before, order.after
		if undo {
			from, to = to, from
		}
		byID := make(map[string]*task, len(from))
		for _, id := range from {
			byID[id] = nil
		}
		var slots []int
		var current []string
		for i, t := range s.Tasks {
			_, included := byID[t.ID]
			if !included || t.Deleted || t.State != "pending" {
				continue
			}
			if t.Day != day || taskSection(t, sections, now) != order.sectionID || byID[t.ID] != nil {
				return false, errors.New("task placement changed since Auto Fit")
			}
			byID[t.ID] = t
			slots, current = append(slots, i), append(current, t.ID)
		}
		remaining := func(order []string) []string {
			return slices.DeleteFunc(slices.Clone(order), func(id string) bool { return byID[id] == nil })
		}
		if !slices.Equal(current, remaining(from)) {
			return false, errors.New("task order changed since Auto Fit")
		}
		for i, id := range remaining(to) {
			if current[i] != id {
				changed = true
				s.Tasks[slots[i]] = byID[id]
			}
		}
	}
	return changed, nil
}
