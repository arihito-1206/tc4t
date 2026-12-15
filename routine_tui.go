package main

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/mattn/go-runewidth"
)

type routineList = sectionList[string]

func (m terminal) routineList() routineList {
	return m.routineListFor(m.listFilter(modeRoutines))
}

func (m terminal) routineListFor(query string) routineList {
	order := m.data.Order
	if query != "" {
		query = strings.ToLower(query)
		order = slices.DeleteFunc(slices.Clone(order), func(id string) bool {
			r := m.data.Routines[id]
			return !matchesListFilter(r.Title, r.Project, query)
		})
	}
	list := groupSections(order, m.app.sections, func(id string) string {
		return m.data.Routines[id].SectionID
	})
	if query != "" {
		list.hideEmptySections()
	}
	return list
}

func (m *terminal) selectRoutine(id string) {
	list := m.routineList()
	if index := slices.Index(list.rows, id); index >= 0 {
		m.routineIndex = index
	}
	m.scrollRoutineList(list)
}

func (m *terminal) scrollRoutines() {
	m.scrollRoutineList(m.routineList())
}

func (m *terminal) scrollRoutineList(list routineList) {
	m.routineIndex, m.routineOffset = list.reveal(m.routineIndex, m.routineOffset, m.listRoom(modeRoutines))
}

func (m *terminal) pageRoutines(list routineList, step int) {
	m.routineIndex, m.routineOffset = list.page(m.routineIndex, m.routineOffset, m.listRoom(modeRoutines), step)
}

func (m terminal) routineTarget(list routineList) string {
	if !list.visible(m.routineIndex, m.routineOffset, m.listRoom(modeRoutines)) {
		return ""
	}
	return list.rows[m.routineIndex]
}

func (m *terminal) routineKey(key string) {
	list := m.routineList()
	id := m.routineTarget(list)
	result := m.listOperation(key, id, len(list.rows)+1, true, "cut", "dd cut · yy copy")
	if result.key != "" {
		m.applyRoutineOperator(result.key, selectedRange(list.rows, m.routineIndex, result.count))
	}
	if result.consumed {
		return
	}
	if m.operator.count != 0 {
		m.operator, m.notice = listOperator{}, ""
	}
	switch key {
	case "/":
		m.openSearch()
		m.scrollRoutines()
		return
	case "esc":
		if m.routineFilter != "" {
			id := m.routineTarget(list)
			m.routineFilter, m.notice = "", ""
			m.selectRoutine(id)
			return
		}
		fallthrough
	case "v", "q":
		m.mode, m.notice = "", ""
		return
	case ":":
		m.openCommand("")
		return
	case "j", "down":
		m.routineIndex++
	case "k", "up":
		m.routineIndex--
	case "g":
		m.routineIndex = 0
	case "G":
		m.routineIndex = len(list.rows) - 1
	case "ctrl+d", "pgdown":
		m.pageRoutines(list, 1)
		return
	case "ctrl+u", "pgup":
		m.pageRoutines(list, -1)
		return
	case "b":
		if id := m.routineTarget(list); id != "" {
			m.openSectionPicker("routine-section", id, m.day, m.data.Routines[id].SectionID)
		}
		return
	case "T":
		if id := m.routineTarget(list); id != "" {
			m.openCommand("routine-at " + id + " ")
		}
		return
	case "e":
		if id := m.routineTarget(list); id != "" {
			r := m.data.Routines[id]
			m.openEstimate("routine-estimate "+id+" ", r.Title, id)
		}
		return
	case "c":
		if id := m.routineTarget(list); id != "" {
			m.openCommand("routine-category " + id + " " + m.data.Routines[id].Category)
		}
		return
	case "P", "C":
		if id := m.routineTarget(list); id != "" {
			m.openCommand("routine-project " + id + " ")
		}
		return
	case "p":
		m.pasteRoutines(id)
		return
	case "U":
		m.undoRoutineCut()
		return
	case "J", "K":
		m.moveRoutine(list, key)
		return
	}
	m.scrollRoutineList(list)
}

func (m *terminal) moveRoutine(list routineList, key string) {
	id := m.routineTarget(list)
	if id == "" {
		return
	}
	step, position, direction := 1, "after", "down"
	if key == "K" {
		step, position, direction = -1, "before", "up"
	}
	// Reorder against the same neighbors even when some rows are filtered out.
	if m.routineFilter != "" {
		list = m.routineListFor("")
	}
	index := slices.Index(list.rows, id)
	next := index + step
	groupIndex := list.groupOf(index)
	if groupIndex < 0 {
		if next >= 0 && next < len(list.rows) && m.execute("routine-move", id, direction) {
			m.selectRoutine(id)
		}
		return
	}
	group := list.groups[groupIndex]
	if next < group.start || next >= group.end {
		groupIndex += step
		if groupIndex < 0 || groupIndex >= len(list.groups) {
			return
		}
		group = list.groups[groupIndex]
		next, position = group.start, "before"
		if step < 0 {
			next, position = group.end-1, "after"
		}
	}
	sectionID := group.section.ID
	if sectionID == "" {
		sectionID = "-"
	}
	args := []string{id, sectionID}
	if group.start < group.end {
		args = append(args, position, list.rows[next])
	}
	if m.execute("routine-place", args...) {
		m.selectRoutine(id)
	}
}

func (m terminal) drawRoutines(b *strings.Builder, line, headerLine func(string), width int) {
	line("  ROUTINES | dd cut | yy copy | p paste | U undo | / filter | j/k select | J/K move | b section | T time | e estimate | c category | P project | :recipe-edit | Esc back")
	list := m.routineList()
	query := m.listFilter(modeRoutines)
	m.drawListFilter(b, line, modeRoutines, query, len(list.rows), width)
	repeatWidth := min(27, max(7, width/3))
	nameWidth := max(8, width-repeatWidth-14)
	if len(list.rows) == 0 && query != "" {
		line("  No matching routines.")
	} else if len(list.rows) == 0 {
		line("  No routines yet. Select a task and press R.")
	} else {
		line(fmt.Sprintf("  %-*s  %-*s %6s", nameWidth, "TASK", repeatWidth, "REPEATS", "EST"))
	}
	list.draw(m.routineOffset, m.listRoom(modeRoutines), width, headerLine, func(i int, id string) {
		r := m.data.Routines[id]
		repeat := r.repeatLabel()
		if len(list.groups) == 0 && r.SectionID != "" {
			repeat += " | " + r.SectionID
		}
		arrow := "  "
		if i == m.routineIndex {
			arrow = "> "
		}
		title := scheduledStartPrefix(r.ScheduledStart) + categoryTitle(r.Title, r.Category)
		name := runewidth.FillRight(runewidth.Truncate(title, nameWidth, "…"), nameWidth)
		repeats := runewidth.FillRight(runewidth.Truncate(repeat, repeatWidth, "…"), repeatWidth)
		line(fmt.Sprintf("%s%s  %s %6s", arrow, name, repeats, estimateColumn(r.Minutes)))
	}, nil)
}

func (m terminal) routineCommandTarget(ref string) *task {
	if ref == "@" {
		return m.target()
	}
	target, _ := findTask(m.data.rows(m.day), ref)
	return target
}

func (m terminal) routineRepeatSuggestions(words []string) []inputSuggestion {
	if len(words) > 3 || (len(words) == 3 && strings.TrimRightFunc(m.input, unicode.IsSpace) != m.input) {
		return nil
	}
	target := m.routineCommandTarget(words[1])
	if target == nil {
		return nil
	}

	query := ""
	if len(words) == 3 {
		query = strings.ToLower(words[2])
	}
	var choices []inputSuggestion
	seen := make(map[string]bool)
	add := func(value, suffix string) {
		if !strings.HasPrefix(strings.ToLower(value), query) {
			return
		}
		rule, err := parseRepeat(value)
		if err != nil {
			return
		}
		canonical := rule.label()
		if seen[canonical] {
			return
		}
		seen[canonical] = true
		choices = append(choices, inputSuggestion{
			label: rule.description() + " · " + value + suffix,
			input: "routine " + words[1] + " " + value + " ",
		})
	}
	if existing, ok := m.data.Routines[target.RoutineID]; ok {
		add(existing.repeatLabel(), " · Current")
	}
	for _, value := range []string{"daily", "weekday", "holiday", "weekly:1:tue", "monthly:1", "monthly:2:tue"} {
		add(value, "")
	}
	if query != "" {
		for _, value := range []string{"daily/2", "mon,wed", "weekly:2:tue"} {
			add(value, "")
		}
	}
	return choices
}

func (m terminal) routineInputPreview(words []string) string {
	settings, err := parseRoutineSettings(words[2:])
	if err != nil {
		return ""
	}
	target := m.routineCommandTarget(words[1])
	if target == nil {
		return ""
	}
	r, exists := m.data.Routines[target.RoutineID]
	if !exists {
		r.FirstDay, r.Minutes = target.Day, target.Minutes
	}
	settings.applyTo(&r, target.Day)

	parts := []string{settings.repeat.description()}
	if r.FirstDay != "" {
		parts = append(parts, "From "+r.FirstDay)
	}
	if r.Minutes != nil {
		parts = append(parts, "Estimate "+estimateLabel(r.Minutes))
	} else if settings.setEstimate {
		parts = append(parts, "No estimate")
	}
	return strings.Join(parts, " · ")
}
