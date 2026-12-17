package main

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func (m *terminal) edit(key tea.KeyPressMsg) tea.Cmd {
	name := key.String()
	projectInput := m.isProjectInput()
	var matches []inputSuggestion
	if name == "tab" || name == "up" || name == "down" || (name == "enter" && m.suggestionActive && projectInput) {
		matches = m.inputSuggestions()
	}
	if len(matches) > 0 {
		switch name {
		case "down", "up":
			step := 1
			if name == "up" {
				step = -1
			}
			if projectInput && !m.suggestionActive {
				m.suggestion = 0
				if step == -1 {
					m.suggestion = len(matches) - 1
				}
			} else {
				m.suggestion = (m.suggestion + step + len(matches)) % len(matches)
			}
			m.suggestionActive = projectInput
			return nil
		case "tab":
			choice := matches[m.suggestion%len(matches)]
			m.input, m.addSource = choice.input, choice.source
			m.inputCursor = len(m.input)
			m.suggestion, m.suggestionActive = 0, false
			return nil
		case "enter":
			m.input = matches[m.suggestion%len(matches)].input
			m.inputCursor = len(m.input)
		}
	}
	m.suggestion, m.suggestionActive = 0, false
	switch name {
	case "esc":
		m.fieldEdit = nil
		m.addSource = nil
		m.estimateHint = nil
		m.endEdit = nil
		m.mode, m.notice = m.commandReturn, ""
		m.input, m.inputCursor, m.commandReturn = "", 0, ""
	case "ctrl+u":
		m.addSource = nil
		m.input, m.inputCursor = "", 0
	case "ctrl+k":
		m.input = m.input[:m.inputCursor]
	case "left", "ctrl+b":
		_, size := utf8.DecodeLastRuneInString(m.input[:m.inputCursor])
		m.inputCursor -= size
	case "right", "ctrl+f":
		_, size := utf8.DecodeRuneInString(m.input[m.inputCursor:])
		m.inputCursor += size
	case "home", "ctrl+a":
		m.inputCursor = 0
	case "end", "ctrl+e":
		m.inputCursor = len(m.input)
	case "backspace":
		_, size := utf8.DecodeLastRuneInString(m.input[:m.inputCursor])
		start := m.inputCursor - size
		m.input = m.input[:start] + m.input[m.inputCursor:]
		m.inputCursor = start
	case "delete":
		_, size := utf8.DecodeRuneInString(m.input[m.inputCursor:])
		m.input = m.input[:m.inputCursor] + m.input[m.inputCursor+size:]
	case "enter":
		return m.submitCommand()
	default:
		if key.Text != "" {
			m.insertCommandText(key.Text)
		}
	}
	return nil
}

func (m *terminal) submitCommand() tea.Cmd {
	input := strings.TrimSpace(m.input)
	if input == "" {
		return nil
	}
	parts := strings.Fields(input)
	rawCommand, args := parts[0], parts[1:]
	cmd := normalizeProjectCommand(rawCommand)
	if len(args) > 0 && args[0] == "@" && m.commandReturn != modeRoutines {
		if edit := m.fieldEdit; edit != nil && cmd == edit.field {
			body := strings.TrimSpace(strings.TrimPrefix(input, rawCommand))
			value := strings.TrimSpace(strings.TrimPrefix(body, "@"))
			if value == "" {
				return nil
			}
			return m.runCommand(input, edit.day, "batch-"+cmd, append([]string{value}, edit.ids...))
		}
		if cmd == "set-end" {
			target := m.endEdit
			if target == nil {
				target = m.target()
			}
			if target != nil {
				return m.runCommand(input, target.Day, cmd, append([]string{target.ID}, args[1:]...))
			}
		}
	}
	m.fieldEdit, m.endEdit = nil, nil
	if cmd == "project-note" {
		open, err := m.openProjectNote(m.commandReturn, strings.TrimSpace(strings.TrimPrefix(input, rawCommand)))
		if err != nil {
			m.notice = err.Error()
			return nil
		}
		m.mode, m.notice = m.commandReturn, ""
		m.input, m.inputCursor, m.commandReturn = "", 0, ""
		m.addSource, m.estimateHint = nil, nil
		return open
	}
	if cmd == "backup" {
		if len(args) != 0 {
			m.notice = "backup takes no arguments"
			return nil
		}
		if m.startupSync != nil {
			m.notice = "Wait for startup sync to finish."
			return nil
		}
		if m.backingUp {
			m.notice = "Backup already in progress."
			return nil
		}
		m.mode = m.commandReturn
		m.input, m.inputCursor, m.commandReturn = "", 0, ""
		m.addSource, m.estimateHint = nil, nil
		m.backingUp = true
		m.notice = "Backing up…"
		return m.backup
	}
	if cmd == "routine-estimate-all" {
		if m.commandReturn != modeRoutines || len(args) != 0 {
			m.notice = "Use :routine-estimate-all without arguments from the routine list."
			return nil
		}
		m.openEstimateReview()
		return nil
	}
	args, ok := m.resolveCommandArgs(input, rawCommand, cmd, args)
	if !ok {
		return nil
	}
	return m.runCommand(input, m.day, cmd, args)
}

func usesSelection(cmd string, position int, view uiMode) bool {
	switch cmd {
	case "recipe", "recipe-edit", "add":
		return false
	case "routine-project":
		return position == 0 && view == modeRoutines
	case "project", "rename":
		return position == 0
	case "batch-project":
		return position > 0
	default:
		return true
	}
}

func (m *terminal) resolveCommandArgs(input, rawCommand, cmd string, args []string) ([]string, bool) {
	if cmd == "start" && len(args) == 0 && (len(m.app.sections) > 0 || m.filter != "") {
		next := firstPending(m.visibleRows())
		if next != nil {
			args = []string{next.ID}
		} else if m.filter != "" || m.sectionID != "" {
			m.notice = "No pending task in this section."
			if m.filter != "" {
				m.notice = "No pending task matches the filter."
			}
			return nil, false
		}
	}
	switch {
	case cmd == "project" && len(args) == 1 && args[0] != "@":
		args = []string{"@", args[0]}
	case (cmd == "project" || cmd == "routine-project") && len(args) >= 2:
		body := strings.TrimSpace(strings.TrimPrefix(input, rawCommand))
		args = []string{args[0], strings.TrimSpace(strings.TrimPrefix(body, args[0]))}
	}
	for i, arg := range args {
		if arg == "@" && usesSelection(cmd, i, m.commandReturn) {
			if m.commandReturn == modeRoutines {
				id := m.routineTarget(m.routineList())
				if !isRoutineCommand(cmd) || i != 0 || id == "" {
					m.notice = "@ requires a selected routine and a routine command."
					return nil, false
				}
				args[i] = id
				continue
			}
			target := m.target()
			if target == nil {
				m.notice = "No task selected."
				return nil, false
			}
			args[i] = target.ID
		}
	}
	return args, true
}

func (m *terminal) runCommand(input, day, cmd string, args []string) tea.Cmd {
	switch cmd {
	case "bulk":
		if len(args) != 0 || m.commandReturn != "" {
			m.notice = "Use :bulk without arguments from the task view."
			return nil
		}
		return m.openBulk()
	case "fit", "fit-undo", "fit-report":
		m.runFitCommand(cmd, args)
		return nil
	case "plan", "ls":
		target := m.target()
		m.planning = cmd == "plan"
		if m.planning {
			m.filter = ""
		}
		m.mode = ""
		m.showList("", target)
	case "status":
		m.mode, m.planning, m.list, m.sectionID, m.filter = "", false, false, "", ""
	case "help":
		m.mode, m.helpOffset = modeHelp, 0
	case "recipe", "recipe-edit":
		edit := cmd == "recipe-edit"
		if len(args) > 1 {
			m.notice = "Use :recipe [@|ID] or :recipe-edit [@|ID]."
			return nil
		}
		ref := "@"
		if len(args) == 1 {
			ref = args[0]
		}
		if !m.showRecipe(m.commandReturn, edit, ref) {
			return nil
		}
	case "routines":
		m.mode = modeRoutines
		m.routineIndex, m.routineOffset = 0, 0
		m.scrollRoutines()
	case "add":
		executeCmd, anchorID := cmd, ""
		if m.list && m.commandReturn != modeRoutines {
			if target := m.target(); target != nil {
				anchorID = target.ID
			}
		}
		if source := m.addSuggestionSource(input); source != nil {
			executeCmd = "add-with-fields"
			args = append([]string{source.Category, source.Project}, args...)
		}
		s, addedID, err := m.app.addTask(context.Background(), m.day, executeCmd, args, anchorID, time.Now())
		if err != nil {
			m.notice = err.Error()
			return nil
		}
		m.data, m.mode, m.notice = s, m.commandReturn, "Saved"
		if m.planning && taskIndex(m.visibleRows(), addedID) < 0 {
			m.filter, m.sectionID = "", ""
		}
		if m.list && m.mode != modeRoutines {
			m.selectTask(addedID)
			m.scroll()
		}
	default:
		if !m.executeDay(day, cmd, args...) {
			return nil
		}
		if m.mode != modeRecipe {
			m.mode = m.commandReturn
		}
	}
	m.addSource = nil
	m.estimateHint = nil
	m.fieldEdit, m.endEdit = nil, nil
	m.input, m.inputCursor, m.commandReturn = "", 0, ""
	return nil
}

func (m *terminal) openCommand(input string) {
	m.addSource = nil
	m.estimateHint = nil
	m.commandReturn, m.mode, m.input, m.notice = m.mode, modeCommand, input, ""
	m.inputCursor, m.suggestion, m.suggestionActive = len(input), 0, false
}

func (m terminal) addSuggestionSource(input string) *task {
	source := m.addSource
	if source == nil || (source.Category == "" && source.Project == "") {
		return nil
	}
	words := strings.Fields(input)
	if len(words) == 0 || words[0] != "add" {
		return nil
	}
	title, _, err := parseAdd(words[1:])
	if err != nil || title != strings.Join(strings.Fields(source.Title), " ") {
		return nil
	}
	return source
}

func (m *terminal) insertCommandText(value string) {
	m.input = m.input[:m.inputCursor] + value + m.input[m.inputCursor:]
	m.inputCursor += len(value)
}

func (m *terminal) openSearch() {
	m.openCommand(m.listFilter(m.mode))
	m.mode = modeSearch
}

func (m *terminal) editSearch(key tea.KeyPressMsg) {
	view := m.commandReturn
	switch key.String() {
	case "enter":
		if view == modeRoutines {
			m.routineFilter = m.listFilter(view)
		} else {
			m.filter = m.listFilter(view)
		}
		m.closeSearch()
		if view == modeRoutines {
			m.scrollRoutines()
		} else {
			m.scroll()
		}
	case "esc":
		m.closeSearch()
		m.resetSearchSelection(view)
	default:
		before := m.input
		m.edit(key)
		if before != m.input {
			m.resetSearchSelection(view)
		}
	}
}

func (m *terminal) closeSearch() {
	m.mode, m.commandReturn, m.input, m.inputCursor = m.commandReturn, "", "", 0
}

func (m *terminal) resetSearchSelection(view uiMode) {
	if view == modeRoutines {
		m.routineIndex, m.routineOffset = 0, 0
		m.scrollRoutines()
		return
	}
	m.selected, m.offset = 0, 0
	m.scroll()
}

func (m terminal) inputPrompt() string {
	if m.mode == modeSearch {
		return "  / "
	}
	return "  : "
}

func (m terminal) commandLine(width int) (string, int) {
	prompt := m.inputPrompt()
	room := max(0, width-len(prompt))
	before := terminalText(m.input[:m.inputCursor], false)
	after := terminalText(m.input[m.inputCursor:], false)
	before = ansi.TruncateLeft(before, max(0, ansi.StringWidth(before)-max(0, room-1)), "")
	used := ansi.StringWidth(before)
	after = ansi.Truncate(after, max(0, room-used), "")
	return "\x1b[36;1m" + prompt + "\x1b[0m" + before + after, min(width-1, len(prompt)+used)
}
