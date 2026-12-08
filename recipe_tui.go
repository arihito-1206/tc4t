package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type recipePanel struct {
	inline, returnInline, deletePending bool
	revealed                            int
	target                              recipeTarget
	title                               string
	steps                               []recipeStep
	index                               int
	prompt                              string
	input                               textinput.Model
	parent                              *recipePanel
}

func (m *terminal) showRecipe(origin uiMode, edit bool, ref string) bool {
	if origin == modeRoutines {
		if !edit {
			m.notice = "Use :recipe-edit for the selected routine."
			return false
		}
		id := ref
		if ref == "@" {
			id = m.routineTarget(m.routineList())
			if id == "" {
				m.notice = "No routine selected."
				return false
			}
		}
		if _, ok := m.data.Routines[id]; !ok {
			m.notice = "Routine not found."
			return false
		}
		m.openRoutineRecipe(id, nil)
	} else if origin == modeRecipe && m.recipe.inline && (ref == "@" || ref == m.recipe.target.taskID) {
		if edit {
			m.recipe.inline, m.recipe.returnInline = false, true
		}
		m.mode, m.notice = modeRecipe, ""
	} else {
		target := m.target()
		if ref != "@" {
			var err error
			target, err = findTask(m.data.rows(m.day), ref)
			if err != nil {
				m.notice = err.Error()
				return false
			}
		}
		if target == nil {
			m.notice = "No task selected."
			return false
		}
		if !edit && len(target.Recipe) == 0 {
			m.mode, m.notice = origin, ""
			return true
		}
		if !edit && ((!m.list && target.State != "running") || (m.list && taskIndex(m.visibleRows(), target.ID) < 0)) {
			m.filter, m.planning = "", false
			m.showList(m.sectionID, target)
		}
		m.openTaskRecipe(target, !edit)
	}
	return true
}

func (m *terminal) openTaskRecipe(t *task, inline bool) {
	p := recipePanel{inline: inline, target: recipeTarget{taskID: t.ID, day: t.Day}, title: t.Title, steps: t.Recipe}
	for i, step := range p.steps {
		if !step.Done {
			p.index = i
			break
		}
	}
	m.recipe, m.mode, m.notice = p, modeRecipe, ""
	if p.inline {
		m.recipe.revealed = 1
		m.selectTask(t.ID)
		m.scroll()
	}
}

func (m *terminal) openRoutineRecipe(id string, parent *recipePanel) {
	r := m.data.Routines[id]
	m.recipe = recipePanel{target: recipeTarget{routineID: id, day: m.day}, title: r.Title, steps: r.Recipe, parent: parent}
	m.mode, m.notice = modeRecipe, ""
}

func (m *terminal) writeRecipe(next []recipeStep, index int) bool {
	p := &m.recipe
	s, err := m.app.saveRecipe(p.target, p.steps, next)
	if err != nil {
		m.notice = err.Error()
		// On reopening, show changes committed by another session.
		if latest, err := m.app.store.load(context.Background()); err == nil {
			latest.fill(m.day)
			m.data = latest
		}
		return false
	}
	if m.day != p.target.day {
		s.fill(m.day)
	}
	m.data = s
	p.steps, p.index = next, min(max(0, index), max(0, len(next)-1))
	m.notice = ""
	return true
}

func (m *terminal) recipeInput(msg tea.Msg) tea.Cmd {
	if m.recipe.prompt == "" {
		return nil
	}
	var cmd tea.Cmd
	m.recipe.input, cmd = m.recipe.input.Update(msg)
	return cmd
}

func (m *terminal) editRecipeStep(key tea.KeyPressMsg) tea.Cmd {
	p := &m.recipe
	switch key.String() {
	case "esc":
		p.prompt, m.notice = "", ""
	case "enter":
		label := strings.TrimSpace(terminalText(p.input.Value(), false))
		if label == "" {
			m.notice = "Enter a step."
			return nil
		}
		next := slices.Clone(p.steps)
		index := p.index
		if p.prompt == "Add" {
			index = min(index+1, len(next))
			next = slices.Insert(next, index, recipeStep{Text: label})
		} else {
			next[index].Text = label
		}
		if m.writeRecipe(next, index) {
			p.prompt = ""
		}
	default:
		return m.recipeInput(key)
	}
	return nil
}

func (m *terminal) recipeKey(key tea.KeyPressMsg) tea.Cmd {
	p := &m.recipe
	name := key.String()
	if p.prompt != "" {
		return m.editRecipeStep(key)
	}
	p.revealed = 0
	pending := p.deletePending
	p.deletePending = false
	if pending {
		m.notice = ""
	}
	if p.inline {
		switch name {
		case "n":
			m.openTaskNote(p.target.task(m.data))
			return nil
		case "l", "L":
			target := p.target.task(m.data)
			m.mode, m.notice = "", ""
			m.navigateTaskView(name, target)
			m.scroll()
			return nil
		case ":":
			m.openCommand("")
			return nil
		case "i":
			p.inline, p.returnInline = false, true
			return nil
		case "a":
			p.inline, p.returnInline = false, true
		case "j", "down", "k", "up", "e", "R", "space", " ":
		default:
			return nil
		}
	}
	switch name {
	case "esc":
		m.notice = ""
		switch {
		case p.parent != nil:
			m.recipe = *p.parent
		case p.target.routineID != "":
			m.mode = modeRoutines
		case p.returnInline && len(p.steps) > 0:
			p.inline, p.returnInline = true, false
			m.selectTask(p.target.taskID)
			m.scroll()
		default:
			m.mode = ""
		}
	case "j", "down":
		p.index = min(p.index+1, max(0, len(p.steps)-1))
	case "k", "up":
		p.index = max(p.index-1, 0)
	case "e":
		if p.target.routineID != "" {
			m.openEstimate("routine-estimate "+p.target.routineID+" ", p.title, p.target.routineID)
		} else if t := p.target.task(m.data); t != nil && t.Day == m.day {
			m.openEstimate("estimate "+t.ID+" ", t.Title, t.RoutineID)
		}
	case "R":
		if t := p.target.task(m.data); t != nil {
			if _, ok := m.data.Routines[t.RoutineID]; ok {
				parent := *p
				m.openRoutineRecipe(t.RoutineID, &parent)
				if !parent.inline && len(parent.steps) > 0 {
					steps := inheritRecipe(parent.steps, m.recipe.steps)
					if !slices.Equal(steps, m.recipe.steps) {
						m.writeRecipe(steps, parent.index)
					}
				}
			}
		}
	case "space", " ":
		if p.target.taskID == "" || len(p.steps) == 0 {
			break
		}
		next := slices.Clone(p.steps)
		i := p.index
		next[i].Done = !next[i].Done
		if next[i].Done {
			for offset := 1; offset < len(next); offset++ {
				candidate := (i + offset) % len(next)
				if !next[candidate].Done {
					i = candidate
					break
				}
			}
		}
		m.writeRecipe(next, i)
	case "J", "K":
		dest := p.index + 1
		if name == "K" {
			dest = p.index - 1
		}
		if dest < 0 || dest >= len(p.steps) {
			break
		}
		next := slices.Clone(p.steps)
		next[p.index], next[dest] = next[dest], next[p.index]
		m.writeRecipe(next, dest)
	case "d", "delete", "backspace":
		if name == "d" && !pending && len(p.steps) > 0 {
			p.deletePending = true
			m.notice = "Press d again to delete the selected step."
			return nil
		}
		if len(p.steps) > 0 {
			next := slices.Clone(p.steps)
			m.writeRecipe(slices.Delete(next, p.index, p.index+1), p.index)
		}
	case "a", "enter":
		if name == "enter" && len(p.steps) == 0 {
			break
		}
		p.input = textinput.New()
		p.input.SetVirtualCursor(false)
		p.input.Prompt = ""
		p.input.SetWidth(max(12, m.width-12))
		p.prompt = "Add"
		if name == "enter" {
			p.prompt = "Rename"
			p.input.SetValue(p.steps[p.index].Text)
			p.input.CursorEnd()
		}
		return p.input.Focus()
	}
	return nil
}

func (m terminal) renderRecipe(width int) (string, *tea.Cursor) {
	p := m.recipe
	var lines []string
	line := func(s string) { lines = append(lines, ansi.Truncate(terminalText(s, false), width, "…")) }
	scope := "Task recipe · " + p.target.day
	if p.target.routineID != "" {
		scope = "Routine recipe · future occurrences"
	}
	line(scope)
	line(p.title)
	if p.target.taskID != "" && len(p.steps) > 0 {
		status := fmt.Sprintf("%d/%d checked", checkedRecipeSteps(p.steps), len(p.steps))
		if t := p.target.task(m.data); t != nil && t.State == "running" {
			status += "   ▶ " + duration(elapsed(t, m.now))
		}
		line(status)
	}
	room := max(1, m.height-9)
	if m.height == 0 {
		room = 12
	}
	p.drawSteps(room, "", line)
	line("")
	var cursor *tea.Cursor
	if p.prompt != "" {
		cursor = p.input.Cursor()
		if cursor != nil {
			cursor.Position.X = min(width-1, cursor.Position.X+len(p.prompt)+2)
			cursor.Position.Y = len(lines)
			cursor.Shape = tea.CursorBar
		}
		lines = append(lines, p.prompt+"  "+p.input.View())
		line("Enter save · Esc cancel")
	} else {
		line("j/k select · J/K move · a add after · Enter rename")
		actions := "dd / Delete remove step · Esc back"
		if p.target.taskID != "" {
			actions = "Space check · " + actions
		}
		line(actions)
		if t := p.target.task(m.data); t != nil {
			if _, ok := m.data.Routines[t.RoutineID]; ok {
				line("R copy steps to routine and edit")
			}
		}
	}
	if m.notice != "" {
		line(m.notice)
	}
	return strings.Join(lines, "\n"), cursor
}

func (p recipePanel) drawSteps(room int, indent string, line func(string)) {
	start := max(0, min(p.index-room/2, len(p.steps)-room))
	for i := start; i < min(len(p.steps), start+room); i++ {
		mark := "  "
		if i == p.index {
			mark = "› "
		}
		box := ""
		if p.target.taskID != "" {
			box = "[ ] "
			if p.steps[i].Done {
				box = "[x] "
			}
		}
		line(indent + fmt.Sprintf("%s%2d  %s%s", mark, i+1, box, p.steps[i].Text))
	}
}

func (m terminal) inlineStepRows() int {
	height := m.height
	if height == 0 {
		height = 24
	}
	return max(1, min(len(m.recipe.steps), (height-12)/2))
}

type recipeReveal struct{ taskID string }

func (m terminal) nextRecipeFrame() tea.Cmd {
	if m.mode != modeRecipe || !m.recipe.inline || m.recipe.revealed == 0 || m.recipe.revealed >= m.inlineStepRows() {
		return nil
	}
	id := m.recipe.target.taskID
	return tea.Tick(24*time.Millisecond, func(time.Time) tea.Msg { return recipeReveal{taskID: id} })
}

func (m terminal) drawInlineRecipe(line func(string)) {
	room := m.inlineStepRows()
	if m.recipe.revealed > 0 {
		room = min(room, m.recipe.revealed)
	}
	m.recipe.drawSteps(room, "           ", line)
}
