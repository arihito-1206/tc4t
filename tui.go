package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

type clockMsg time.Time

type uiMode string

const (
	modeCommand        uiMode = "command"
	modeSearch         uiMode = "search"
	modeRoutines       uiMode = "routines"
	modeEstimateReview uiMode = "estimate-review"
	modeSectionPicker  uiMode = "section-picker"
	modeHelp           uiMode = "help"
	modeTimeline       uiMode = "timeline"
	modeRecipe         uiMode = "recipe"
	modeNote           uiMode = "note"
	modeBulk           uiMode = "bulk"
	modeFitReport      uiMode = "fit-report"
)

type taskList = sectionList[*task]

type taskFieldEdit struct {
	field, day, current string
	ids, titles         []string
}

type terminal struct {
	bulk                                          bulkEditor
	fit                                           fitUI
	noteReturn                                    uiMode
	keyPrefix                                     string
	recipe                                        recipePanel
	projectNotesRoot                              string
	dayEndTarget                                  string
	startupSync, backup                           tea.Cmd
	backingUp                                     bool
	endEdit                                       *task
	fieldEdit                                     *taskFieldEdit
	timelineOffset                                int
	helpOffset                                    int
	suggestion                                    int
	suggestionActive                              bool
	addSource                                     *task
	estimateHint                                  *estimateSuggestion
	review                                        estimateReview
	inputCursor                                   int
	routineOffset                                 int
	app                                           application
	data                                          *state
	sectionID                                     string
	picker                                        sectionPicker
	day                                           string
	now                                           time.Time
	pinned, splash, list, planning                bool
	selected, offset, routineIndex, width, height int
	input, notice, noteID, noteDay                string
	operator                                      listOperator
	routineClipboard                              routineClipboard
	yanked                                        []taskCopy
	// mode is the screen that owns the keyboard; "" is the task list or focus view.
	// commandReturn is the mode to restore when command or search input closes.
	mode, commandReturn   uiMode
	filter, routineFilter string
	resetID               string
	note                  noteEditor
}

// clock fires just after each whole second, the finest unit the screen shows.
func clock() tea.Cmd {
	return tea.Tick(untilNextSecond(time.Now()), func(t time.Time) tea.Msg { return clockMsg(t) })
}

func untilNextSecond(now time.Time) time.Duration {
	return time.Second - time.Duration(now.Nanosecond()) + 10*time.Millisecond
}

type splashDone struct{}

func (m terminal) Init() tea.Cmd {
	return tea.Batch(m.startupSync, clock(), tea.Tick(1800*time.Millisecond, func(time.Time) tea.Msg { return splashDone{} }))
}

func (m *terminal) execute(cmd string, args ...string) bool {
	return m.executeDay(m.day, cmd, args...)
}

func (m *terminal) executeDay(day, cmd string, args ...string) bool {
	var selected *task
	if m.list {
		selected = m.target()
	}
	s, err := m.app.execute(context.Background(), day, cmd, args, time.Now())
	if err != nil {
		m.notice = err.Error()
		return false
	}
	if day != m.day {
		s.fill(m.day)
	}
	switching := m.list && (cmd == "start" || cmd == "start-contiguous") && m.data.running() != nil
	m.data = s
	if cmd == "cut" {
		m.yanked = nil
	}
	switch cmd {
	case "interrupt", "start", "start-contiguous":
		running := s.running()
		if cmd == "interrupt" {
			m.day, m.pinned = running.Day, false
		}
		if m.list {
			if (cmd == "interrupt" || switching) && taskIndex(m.visibleRows(), running.ID) < 0 {
				m.filter, m.sectionID = "", ""
			}
			m.selectTask(running.ID)
			m.scroll()
		}
		if len(running.Recipe) > 0 {
			m.openTaskRecipe(running, true)
		}
	default:
		if selected != nil {
			m.selectTask(selected.ID)
		}
	}
	m.notice = "Saved"
	return true
}

func (m *terminal) pasteYanked(target *task, args []string) {
	s, err := m.app.pasteCopies(context.Background(), m.day, args, m.yanked, time.Now())
	if err != nil {
		m.notice = err.Error()
		return
	}
	m.data = s
	if target != nil {
		m.selectTask(target.ID)
	}
	m.notice = fmt.Sprintf("Pasted %d copied task(s).", len(m.yanked))
}

func (m *terminal) changeDay(delta int) {
	d, _ := time.Parse(dateLayout, m.day)
	m.showDay(d.AddDate(0, 0, delta).Format(dateLayout), true)
}

func (m *terminal) showDay(day string, pinned bool) {
	s, err := m.app.execute(context.Background(), day, "status", nil, m.now)
	if err != nil {
		m.notice = err.Error()
		return
	}
	// Landing on today follows midnight again, exactly like Alt+t.
	m.data, m.day, m.pinned = s, day, pinned && day != m.now.Format(dateLayout)
	m.selected, m.offset = 0, 0
	m.operator, m.keyPrefix = listOperator{}, ""
	m.list = true
	m.scroll()
}

func (m terminal) target() *task {
	return m.targetIn(m.taskList())
}

func (m terminal) targetIn(list taskList) *task {
	if !m.list {
		if t := m.data.running(); t != nil {
			return t
		}
		return firstPending(list.rows)
	}
	if !list.visible(m.selected, m.offset, m.room()) {
		return nil
	}
	return list.rows[m.selected]
}

func firstPending(rows []*task) *task {
	for _, t := range rows {
		if t.State == "pending" {
			return t
		}
	}
	return nil
}

func (m terminal) visibleRows() []*task {
	return m.taskList().rows
}

func (m terminal) taskFilter() string {
	return m.listFilter("")
}

func (m terminal) listFilter(view uiMode) string {
	if m.searching(view) {
		return strings.TrimSpace(m.input)
	}
	if view == modeRoutines {
		return m.routineFilter
	}
	return m.filter
}

func (m terminal) searching(view uiMode) bool {
	return m.mode == modeSearch && m.commandReturn == view
}

func (m terminal) showingRoutines() bool {
	return m.mode == modeRoutines || m.searching(modeRoutines)
}

func matchesListFilter(title, project, query string) bool {
	return strings.Contains(strings.ToLower(title), query) ||
		strings.Contains(strings.ToLower(project), query)
}

func (m terminal) taskList() taskList {
	return m.taskListFor(m.data.rows(m.day), m.taskFilter(), m.sectionID, m.planning)
}

func (m terminal) taskListFor(rows []*task, query, sectionID string, remainingOnly bool) taskList {
	// Filtering compacts the slice in place. Preserve the full day for totals.
	if remainingOnly || query != "" || sectionID != "" {
		rows = slices.Clone(rows)
	}
	if remainingOnly {
		rows = slices.DeleteFunc(rows, func(t *task) bool { return t.State == "done" })
		if len(rows) == 0 {
			return taskList{}
		}
	}
	if query != "" {
		query = strings.ToLower(query)
		rows = slices.DeleteFunc(rows, func(t *task) bool {
			return !matchesListFilter(t.Title, t.Project, query)
		})
	}
	sections := m.app.sections
	if len(sections) == 0 {
		return taskList{rows: rows}
	}
	if sectionID != "" {
		visible := rows[:0]
		for _, t := range rows {
			if taskSection(t, sections, m.now) == sectionID {
				visible = append(visible, t)
			}
		}
		return taskList{rows: visible}
	}
	list := groupSections(rows, sections, func(t *task) string {
		return taskSection(t, sections, m.now)
	})
	if query != "" {
		list.hideEmptySections()
	}
	return list
}

func (m *terminal) showList(sectionID string, target *task) {
	m.list, m.sectionID, m.selected, m.offset = true, sectionID, 0, 0
	if target != nil {
		m.selectTask(target.ID)
	}
	m.scroll()
}

func (m *terminal) selectTask(id string) {
	if i := taskIndex(m.visibleRows(), id); i >= 0 {
		m.selected = i
	}
}

func taskIndex(rows []*task, id string) int {
	return slices.IndexFunc(rows, func(t *task) bool { return t.ID == id })
}

func (m *terminal) scroll() {
	m.selected, m.offset = m.taskList().reveal(m.selected, m.offset, m.room())
}

func (m *terminal) pageList(list taskList, step int) {
	m.selected, m.offset = list.page(m.selected, m.offset, m.room(), step)
}

func (m terminal) room() int {
	mode := m.mode
	if mode == modeSearch {
		mode = m.commandReturn
	}
	return m.listRoom(mode)
}

func (m terminal) listRoom(mode uiMode) int {
	height := m.height
	if height == 0 {
		height = 24
	}
	reserved := 12
	if mode == modeRecipe && m.recipe.inline {
		reserved += m.inlineStepRows()
	}
	if m.searching(mode) || (mode == "" && m.list && m.filter != "") ||
		(mode == modeRoutines && m.routineFilter != "") {
		reserved++
	}
	if m.sectionID != "" && mode != modeRoutines {
		reserved += sectionHeaderHeight
	}
	return max(1, height-reserved)
}

func (m terminal) noteTask() *task {
	for _, t := range m.data.Tasks {
		if t.ID == m.noteID && !t.Deleted {
			return t
		}
	}
	return nil
}

func (m *terminal) handleKeyPrefix(name string) (tea.Cmd, bool) {
	if prefix := m.keyPrefix; prefix != "" {
		m.keyPrefix, m.notice = "", ""
		switch {
		case prefix == "a":
			if name != "t" {
				return nil, false
			}
			m.mode, m.commandReturn, m.input, m.inputCursor = m.commandReturn, "", "", 0
			if m.target() == nil {
				m.notice = "No task selected."
			} else {
				m.openCommand("at @ ")
			}
			return nil, true
		case prefix == "r" && name == "r" && m.mode == modeRecipe && m.recipe.inline:
			m.mode = ""
			m.scroll()
			return nil, true
		case prefix == "r" && (name == "r" || name == "e"):
			m.showRecipe(m.mode, name == "e", "@")
			return m.nextRecipeFrame(), true
		case prefix == "m" && name == "v":
			if m.target() == nil {
				m.notice = "No task selected."
			} else {
				m.openCommand("mv @ ")
			}
			return nil, true
		case name == "esc":
			return nil, true
		}
	}
	if (name == "r" && (m.mode == "" || m.mode == modeRoutines || m.mode == modeRecipe && m.recipe.inline)) || (name == "m" && m.mode == "") {
		m.keyPrefix = name
		m.operator, m.resetID = listOperator{}, ""
		switch {
		case name == "m":
			m.notice = "v rename task · Esc cancel"
		case m.mode == modeRoutines:
			m.notice = "e edit routine recipe · Esc cancel"
		case m.mode == modeRecipe:
			m.notice = "r close recipe · e edit recipe · Esc cancel"
		default:
			m.notice = "r show recipe · e edit recipe · Esc cancel"
		}
		return nil, true
	}
	return nil, false
}

func (m terminal) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch event := msg.(type) {
	case recipeReveal:
		if m.mode == modeRecipe && m.recipe.inline && m.recipe.revealed > 0 && m.recipe.target.taskID == event.taskID {
			m.recipe.revealed += max(1, (m.inlineStepRows()+4)/5)
			if m.recipe.revealed >= m.inlineStepRows() {
				m.recipe.revealed = 0
			}
			return m, m.nextRecipeFrame()
		}
	case projectNoteClosed:
		m.finishProjectNote(event)
	case backupResult:
		m.backingUp = false
		m.notice = "Backup pushed."
		if event.err != nil {
			m.notice = "Backup failed: " + event.err.Error()
		}
	case startupSyncResult:
		m.startupSync = nil
		m.finishStartupSync(event.err)
	case tea.WindowSizeMsg:
		m.width, m.height = event.Width, event.Height
		m.scroll()
		if m.showingRoutines() || (m.mode == modeCommand && m.commandReturn == modeRoutines) {
			m.scrollRoutines()
		}
		if m.mode == modeNote {
			m.layoutNote()
		}
		if m.mode == modeBulk {
			m.layoutBulk()
		}
	case splashDone:
		m.splash = false
	case clockMsg:
		now := time.Time(event)
		m.now = now
		if !m.pinned && m.day != now.Format(dateLayout) {
			next := now.Format(dateLayout)
			if s, err := m.app.execute(context.Background(), next, "status", nil, now); err == nil {
				if m.mode == modeRecipe && m.recipe.inline {
					m.mode = ""
				}
				m.day, m.data = next, s
				if m.operator != (listOperator{}) || m.keyPrefix != "" {
					m.keyPrefix = ""
					m.operator, m.notice = listOperator{}, ""
				}
				m.selected, m.offset = 0, 0
				m.scroll()
				if m.showingRoutines() {
					m.scrollRoutines()
				}
			} else {
				m.notice = err.Error()
			}
		}
		return m, clock()
	case tea.PasteMsg:
		if m.mode == modeBulk {
			return m.updateBulk(event)
		}
		if m.mode == modeRecipe {
			cmd := m.recipeInput(event)
			return m, cmd
		}
		if m.mode == modeNote {
			return m.updateNote(msg)
		}
		if m.mode == modeCommand || m.mode == modeSearch {
			m.keyPrefix = ""
			before := m.input
			m.insertCommandText(strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return ' '
				}
				return r
			}, event.Content))
			if m.mode == modeSearch && m.input != before {
				m.resetSearchSelection(m.commandReturn)
			}
			m.suggestion, m.suggestionActive = 0, false
		}
	case tea.KeyPressMsg:
		if event.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if event.String() == "ctrl+z" {
			return m, tea.Suspend
		}
		m.splash = false
		if m.mode == modeBulk {
			return m.updateBulk(event)
		}
		name := event.String()
		if cmd, handled := m.handleKeyPrefix(name); handled {
			return m, cmd
		}
		if m.mode == modeRecipe {
			cmd := m.recipeKey(event)
			return m, cmd
		}
		if m.mode == modeNote {
			return m.updateNote(event)
		}
		if m.mode == modeCommand {
			cmd := m.edit(event)
			if frame := m.nextRecipeFrame(); frame != nil {
				cmd = tea.Batch(cmd, frame)
			}
			if m.mode == modeRoutines {
				m.scrollRoutines()
			} else {
				m.scroll()
			}
			return m, cmd
		} else if m.mode == modeSearch {
			m.editSearch(event)
			return m, nil
		} else if m.mode == modeEstimateReview {
			m.estimateReviewKey(event.String())
		} else if m.mode == modeFitReport {
			m.fitReportKey(name)
		} else if name == "O" && (m.mode == "" || m.mode == modeRoutines) {
			m.operator = listOperator{}
			cmd, err := m.openProjectNote(m.mode, "")
			m.notice = ""
			if err != nil {
				m.notice = err.Error()
			}
			return m, cmd
		} else if m.mode == modeRoutines {
			m.routineKey(event.String())
		} else if m.mode == modeSectionPicker {
			m.sectionPickerKey(event.String())
		} else {
			if m.normalKey(event.String()) {
				return m, tea.Quit
			}
			return m, m.nextRecipeFrame()
		}
		m.scroll()
	default:
		if m.mode == modeBulk {
			return m.updateBulk(msg)
		}
		if m.mode == modeRecipe {
			cmd := m.recipeInput(msg)
			return m, cmd
		}
		if m.mode == modeNote {
			return m.updateNote(msg)
		}
	}
	return m, nil
}
