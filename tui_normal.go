package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

func (m *terminal) moveTask(list taskList, target *task, key string) {
	if target == nil || target.State != "pending" {
		m.notice = "Select a pending task."
		return
	}
	index := taskIndex(list.rows, target.ID)
	if index < 0 {
		return
	}
	step, position, entry := 1, "after", "before"
	if key == "K" {
		step, position, entry = -1, "before", "after"
	}
	groupIndex := list.groupOf(index)
	start, end := 0, len(list.rows)
	if groupIndex >= 0 {
		group := list.groups[groupIndex]
		start, end = group.start, group.end
	}
	for i := index + step; i >= start && i < end; i += step {
		if list.rows[i].State == "pending" {
			m.execute("move", target.ID, position, list.rows[i].ID)
			return
		}
	}
	if !m.list || groupIndex < 0 {
		return
	}
	now := time.Now()
	next := groupIndex + step
	for next >= 0 && next < len(list.groups) {
		candidate := list.groups[next].section
		if candidate.ID == "" || !sectionEnded(candidate, target.Day, now) {
			break
		}
		next += step
	}
	if next < 0 || next >= len(list.groups) {
		m.notice = "No section available in that direction (earlier sections have already ended)."
		return
	}
	destination := list.groups[next]
	sectionID := destination.section.ID
	if sectionID == "" {
		sectionID = "-"
	}
	args := []string{target.ID, sectionID}
	members := list.rows[destination.start:destination.end]
	if step < 0 {
		for i := len(members) - 1; i >= 0; i-- {
			if members[i].State == "pending" {
				args = append(args, entry, members[i].ID)
				break
			}
		}
	} else if first := firstPending(members); first != nil {
		args = append(args, entry, first.ID)
	}
	m.execute("move-section", args...)
}

func (m *terminal) applyTaskOperator(operator string, rows []*task) {
	if operator == "y" {
		m.yanked = make([]taskCopy, len(rows))
		for i, t := range rows {
			m.yanked[i] = snapshotTask(t)
		}
		m.notice = fmt.Sprintf("Copied %d task(s). p paste.", len(rows))
		return
	}
	ids := make([]string, len(rows))
	for i, t := range rows {
		ids[i] = t.ID
	}
	if m.execute("cut", ids...) {
		m.notice = fmt.Sprintf("Cut %d task(s). p paste pending · U restore.", len(ids))
	}
}

// handleListPrefix handles the vim-style count prefix and the d/y/c/C pending
// operators while the task list has focus. It reports whether key was fully
// consumed; when false, normalKey's main switch still runs for that key.
func (m *terminal) handleListPrefix(key string, rows []*task, target *task) bool {
	if !m.list {
		return false
	}
	id := ""
	if target != nil {
		id = target.ID
	}
	result := m.listOperation(key, id, len(rows)+1, true, "cut", "dd cut · yy copy · c category · P project · b section")
	if result.key != "" {
		m.applyTaskOperator(result.key, selectedRange(rows, m.selected, result.count))
	}
	if result.consumed {
		return true
	}
	if key == "P" || key == "C" || (key == "c" && m.operator.count > 0) {
		count := max(1, m.operator.count)
		m.operator.count = 0
		if target == nil {
			m.notice = "No task selected."
			return true
		}
		field := "category"
		if key == "P" || key == "C" {
			field = "project"
		}
		edit := &taskFieldEdit{field: field, day: m.day}
		if field == "project" {
			edit.current = target.Project
		}
		for _, t := range selectedRange(rows, m.selected, count) {
			edit.ids = append(edit.ids, t.ID)
			edit.titles = append(edit.titles, t.Title)
			if field == "project" && t.Project != edit.current {
				edit.current = ""
			}
		}
		m.openCommand(field + " @ ")
		m.fieldEdit = edit
		return true
	}
	if m.operator.count != 0 && key != "b" {
		m.operator.count, m.notice = 0, ""
	}
	return false
}

func (m *terminal) normalKey(key string) bool {
	if m.mode == modeTimeline {
		m.timelineKey(key)
		return false
	}
	if m.mode == modeHelp {
		switch key {
		case "down", "j":
			m.helpOffset = min(m.helpOffset+1, max(0, len(helpLines)-m.helpRows()))
		case "up", "k":
			m.helpOffset = max(0, m.helpOffset-1)
		default:
			m.mode = ""
		}
		return false
	}
	confirmReset := m.resetID
	m.resetID = ""
	if confirmReset != "" && key != "u" {
		m.notice = ""
	}
	followSelection := true
	defer func() {
		if followSelection {
			m.scroll()
		}
	}()
	list := m.taskList()
	rows := list.rows
	target := m.targetIn(list)
	if m.handleListPrefix(key, rows, target) {
		return false
	}
	switch key {
	case "q":
		return true
	case "/":
		m.list = true
		m.openSearch()
	case "esc":
		m.notice = ""
		if m.filter != "" {
			m.filter = ""
			m.showList(m.sectionID, target)
			break
		}
		if m.planning {
			if m.sectionID == "" {
				m.planning = false
			}
			m.showList("", target)
		} else if m.sectionID != "" {
			m.list, m.sectionID = false, ""
		}
	case "l", "L":
		m.navigateTaskView(key, target)
	// The composed characters ("˙", "¬", "†", "ß" below) are what some terminals
	// report for Option+letter on macOS instead of "alt+<letter>"; keep both.
	case "alt+h", "˙":
		m.changeDay(-1)
	case "alt+l", "¬":
		m.changeDay(1)
	case "alt+t", "†":
		m.showDay(m.now.Format(dateLayout), false)
	case "j", "down":
		m.list = true
		m.selected++
	case "k", "up":
		m.list = true
		m.selected--
	case "ctrl+d", "pgdown":
		m.list = true
		m.pageList(list, 1)
		followSelection = false
	case "ctrl+u", "pgup":
		m.list = true
		m.pageList(list, -1)
		followSelection = false
	case "g":
		m.list = true
		m.selected = 0
	case "G":
		m.list = true
		m.selected = len(rows) - 1
	case "f":
		if m.list && m.day == m.now.Format(dateLayout) {
			m.focusNextTask(list)
		}
	case "J", "K":
		if m.filter != "" {
			list = m.taskListFor(m.data.rows(m.day), "", m.sectionID, m.planning)
		}
		m.moveTask(list, target, key)
	case "p":
		if !m.list {
			m.notice = "Open the task list to paste."
			break
		}
		args := []string{}
		if target != nil {
			args = []string{"after", target.ID}
		} else if m.sectionID != "" {
			args = []string{"section", m.sectionID}
		}
		if len(m.yanked) > 0 {
			m.pasteYanked(target, args)
		} else {
			m.execute("paste", args...)
		}
	case "I":
		m.execute("interrupt")
	case "s", "enter", "alt+s", "ß":
		if target == nil {
			m.notice = "No task selected."
			break
		}
		if target.State == "running" && (key == "s" || key == "enter") {
			m.execute("done")
			break
		}
		cmd := "start"
		if key == "s" || key == "enter" {
			cmd = "start-contiguous"
		}
		m.execute(cmd, target.ID)
	case "U":
		if m.list {
			m.execute("undo-delete")
		}
	case "u":
		if m.list && target != nil {
			// Clearing a recorded log cannot be undone, so ask once.
			if len(target.Sessions) > 0 && confirmReset != target.ID {
				m.resetID = target.ID
				m.notice = "Press u again to clear the recorded time | any other key cancels"
				break
			}
			m.execute("reset", target.ID)
		}
	case "b":
		count := max(1, m.operator.count)
		m.operator.count = 0
		if target == nil {
			m.notice = "No task selected."
			break
		}
		selected := []*task{target}
		if m.list {
			if count > len(rows)-m.selected || list.groupOf(m.selected) != list.groupOf(m.selected+count-1) {
				m.notice = "Not enough tasks in this section."
				break
			}
			selected = rows[m.selected : m.selected+count]
		}
		ids := make([]string, 0, count)
		for _, task := range selected {
			if task.State != "pending" {
				break
			}
			ids = append(ids, task.ID)
		}
		if len(ids) != count {
			m.notice = "Select consecutive pending tasks."
			break
		}
		m.openSectionPicker("batch-section", target.ID, target.Day, target.SectionID)
		m.picker.taskIDs = ids
	case "v":
		m.mode = modeRoutines
		m.routineIndex, m.routineOffset = 0, 0
		m.scrollRoutines()
		m.notice = ""
	case "t":
		m.mode, m.timelineOffset = modeTimeline, 0
	case "?":
		m.mode, m.helpOffset = modeHelp, 0
	case "n":
		m.openTaskNote(target)
	case "F":
		if target == nil || len(target.Sessions) == 0 {
			m.notice = "Select a task with recorded execution intervals."
			break
		}
		m.endEdit = target
		m.openCommand("set-end @ ")
	case ":", "i", "a", "e", "S", "R", "c":
		prefix := map[string]string{"a": "add ", "e": "estimate @ ", "S": "set-start @ ", "R": "routine @ ", "c": "category @ "}[key]
		if strings.Contains(prefix, "@") && target == nil {
			m.notice = "No task selected."
			break
		}
		if key == "R" {
			if _, exists := m.data.Routines[target.RoutineID]; !exists && !target.hasCompletedLog() {
				m.notice = "Select a completed task with recorded time to create a routine."
				break
			}
		}
		if key == "e" {
			m.openEstimate(prefix, target.Title, target.RoutineID)
		} else {
			m.openCommand(prefix)
		}
		if key == "a" {
			m.keyPrefix = key
		}
	}
	return false
}

func (m *terminal) focusNextTask(list taskList) {
	if index := slices.IndexFunc(list.rows, func(t *task) bool { return t.State == "running" }); index >= 0 {
		m.selected = index
		return
	}
	current, ok := sectionAt(m.app.sections, m.now)
	if !ok {
		return
	}
	if m.sectionID != "" {
		list = m.taskListFor(m.data.rows(m.day), m.taskFilter(), "", m.planning)
	}
	index := nextUnstartedIndex(list, current)
	if index < 0 {
		return
	}
	if m.sectionID != "" {
		target := list.rows[index]
		m.showList(target.SectionID, target)
		return
	}
	m.selected = index
}

func nextUnstartedIndex(list taskList, current section) int {
	for _, group := range list.groups {
		if group.section.ID == "" || group.section.Start < current.Start {
			continue
		}
		for i := group.start; i < group.end; i++ {
			task := list.rows[i]
			if task.State == "pending" && !task.legacyPaused() {
				return i
			}
		}
	}
	return -1
}

func (m *terminal) navigateTaskView(key string, target *task) {
	switch key {
	case "l":
		if !m.list || m.sectionID != "" {
			m.showList("", target)
		} else {
			m.list, m.planning, m.filter = false, false, ""
		}
	case "L":
		if m.sectionID != "" {
			m.list, m.planning, m.sectionID, m.notice, m.filter = false, false, "", "", ""
			break
		}
		s, ok := sectionAt(m.app.sections, m.now)
		if !ok {
			m.notice = "No section at the current time."
			if len(m.app.sections) == 0 {
				m.notice = "Set sections in config.json to use this view."
			}
			break
		}
		m.showList(s.ID, target)
		m.notice = ""
	}
}
