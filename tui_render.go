package main

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

func startupScreen(width, height int) tea.View {
	background := lipgloss.NewStyle().Background(lipgloss.Color("#121922"))
	ink := background.Foreground(lipgloss.Color("#E2EAF2"))
	accent := ink.Foreground(lipgloss.Color("#85BDBF"))
	subtitle := ink.Foreground(lipgloss.Color("#96A5B5"))
	initial := ink.Bold(true)
	center := func(blockWidth int, line string) string {
		return background.Render(strings.Repeat(" ", (width-blockWidth)/2)) + line
	}

	letterT := [...]string{
		"███████",
		"███████",
		"  ███  ",
		"  ███  ",
		"  ███  ",
		"  ███  ",
		"  ███  ",
	}
	letterC := [...]string{
		" ██████",
		"███████",
		"██     ",
		"██     ",
		"██     ",
		"███████",
		" ██████",
	}
	digitFour := [...]string{
		"  ██ ██",
		" ███ ██",
		" ██  ██",
		"██   ██",
		"███████",
		"     ██",
		"     ██",
	}
	const baseLogoWidth = 34
	scale := 1
	if width >= 2*baseLogoWidth+8 {
		scale = 2
	}
	widen := func(row string) string {
		if scale == 1 {
			return row
		}
		var line strings.Builder
		for _, cell := range row {
			line.WriteRune(cell)
			line.WriteRune(cell)
		}
		return line.String()
	}
	gap := strings.Repeat(" ", 2*scale)
	lines := make([]string, 0, len(letterT)+7)
	for row := range letterT {
		t := widen(letterT[row])
		c := widen(letterC[row])
		four := widen(digitFour[row])
		lines = append(lines, center(baseLogoWidth*scale,
			ink.Render(t+gap+c+gap)+accent.Render(four)+ink.Render(gap+t)))
	}
	const productSubtitle = "TaskChute for Terminal"
	const messageWidth = len("Create Tomorrow.")
	lines = append(lines,
		"",
		center(len(productSubtitle), subtitle.Render(productSubtitle)),
		"", "",
		center(messageWidth, initial.Render("T")+ink.Render("oday ")+accent.Render("C")+ink.Render("ounts.")),
		center(messageWidth, accent.Render("C")+ink.Render("hoose. ")+accent.Render("C")+ink.Render("lear.")),
		center(messageWidth, accent.Render("C")+ink.Render("reate ")+initial.Render("T")+ink.Render("omorrow.")),
	)
	screen := lipgloss.Place(width, height, lipgloss.Left, lipgloss.Center,
		strings.Join(lines, "\n"), lipgloss.WithWhitespaceStyle(background))
	view := tea.NewView(screen)
	view.AltScreen = true
	return view
}

func (m terminal) View() tea.View {
	width := m.width
	if width == 0 {
		width = 80
	}
	if m.splash && width >= 42 && m.height >= 15 {
		return startupScreen(width, m.height)
	}
	var cursor *tea.Cursor
	if m.mode == modeNote {
		raw, noteCursor := m.renderNote(width)
		view := tea.NewView(raw)
		view.Cursor, view.AltScreen = noteCursor, true
		return view
	}
	if m.mode == modeBulk {
		raw, bulkCursor := m.renderBulk(width)
		view := tea.NewView(raw)
		view.Cursor, view.AltScreen = bulkCursor, true
		return view
	}
	if m.mode == modeRecipe && !m.recipe.inline {
		raw, cursor := m.renderRecipe(width)
		view := tea.NewView(raw)
		view.Cursor, view.AltScreen = cursor, true
		return view
	}
	raw := m.render(width)
	if m.mode == modeCommand || m.mode == modeSearch {
		_, x := m.commandLine(width)
		for y, line := range strings.Split(raw, "\n") {
			if strings.HasPrefix(ansi.Strip(line), m.inputPrompt()) {
				cursor = tea.NewCursor(x, y)
				cursor.Shape = tea.CursorBar
				break
			}
		}
	}
	view := tea.NewView(raw)
	view.Cursor = cursor
	view.AltScreen = true
	return view
}

// dayProgress counts the whole displayed day, including tasks outside the current filter.
func (m terminal) dayProgress(width int, rows []*task) string {
	started, done, total := 0, 0, len(rows)
	for _, task := range rows {
		if task.State == "done" {
			done++
		}
		if task.State == "done" || task.State == "running" || task.legacyPaused() {
			started++
		}
	}

	count := fmt.Sprintf("%d / %d started", started, total)
	complete := total > 0 && done == total
	if complete {
		count += " 🎉"
	}
	label := "Today"
	if m.day != m.now.Format(dateLayout) {
		label = "Day"
	}
	prefix := "  " + label + "  "
	cells := min(10, width-ansi.StringWidth(prefix+count)-2)
	if cells < 4 || total == 0 {
		return ansi.Truncate(prefix+count, width, "…")
	}

	filled := started * cells / total
	cyan := lipgloss.NewStyle().Foreground(lipgloss.Color("#55D9DC"))
	violet := lipgloss.NewStyle().Foreground(lipgloss.Color("#B38CFF"))
	gold := lipgloss.NewStyle().Foreground(lipgloss.Color("#FFD166"))
	muted := lipgloss.NewStyle().Foreground(lipgloss.Color("#51586A"))
	var bar strings.Builder
	for i := range cells {
		if i >= filled {
			bar.WriteString(muted.Render("▱"))
			continue
		}
		style := cyan
		switch {
		case i*5 >= cells*4:
			style = gold
		case i*2 >= cells:
			style = violet
		}
		bar.WriteString(style.Render("▰"))
	}
	countStyle := lipgloss.NewStyle().Bold(true)
	if complete {
		countStyle = gold.Bold(true)
	}
	return prefix + bar.String() + "  " + countStyle.Render(count)
}

func dayEndDisplay(finish, target string, forecast output, location *time.Location) (string, string) {
	const defaultColor = "\x1b[1;35m"
	finish = "Day ends " + finish
	if target == "" || !forecast.Available {
		return finish, defaultColor
	}
	day, err := time.ParseInLocation(dateLayout, forecast.Day, location)
	if err != nil {
		return finish, defaultColor
	}
	minutes := sectionMinute(target)
	deadline := time.Date(day.Year(), day.Month(), day.Day(), minutes/60, minutes%60, 0, 0, location)
	finish += " / " + target
	over := forecast.Finish.Truncate(time.Minute).Sub(deadline)
	if over > 0 {
		return fmt.Sprintf("%s (+%dm)", finish, over/time.Minute), "\x1b[1;31m"
	}
	return finish, "\x1b[1;34m"
}

// Filtered views still show capacity for the full section. Build the full list
// only when a visible header needs it, and reuse it for the rest of the frame.
func (m terminal) sectionCapacityForView(fullDayList func() taskList, filtered bool) func(section, []*task) string {
	return func(s section, members []*task) string {
		if sectionEnded(s, m.day, m.now) {
			return ""
		}
		if !filtered {
			return sectionCapacity(s, members)
		}
		full := fullDayList()
		for _, group := range full.groups {
			if group.section.ID == s.ID {
				return sectionCapacity(s, full.rows[group.start:group.end])
			}
		}
		return ""
	}
}

func (m terminal) render(width int) string {
	if m.mode == modeBulk {
		raw, _ := m.renderBulk(width)
		return raw
	}
	if m.mode == modeFitReport {
		return m.renderFitReport(width)
	}
	if m.mode == modeRecipe && !m.recipe.inline {
		raw, _ := m.renderRecipe(width)
		return raw
	}
	if m.mode == modeEstimateReview {
		return m.renderEstimateReview(width)
	}
	if m.mode == modeTimeline {
		return m.timelineView(width)
	}
	if m.mode == modeHelp {
		return m.helpView(width)
	}
	if m.mode == modeSectionPicker {
		return m.sectionPickerView(width)
	}
	var b strings.Builder
	line := func(s string) {
		fmt.Fprintln(&b, runewidth.Truncate(terminalText(s, false), max(1, width), "…"))
	}
	headerLine := func(s string) { fmt.Fprintln(&b, s) }
	viewLabel := ""
	if m.planning {
		viewLabel = "PLAN | "
	}
	line("  " + viewLabel + dateWithWeekday(m.day) + " | Alt+h/l: day | Alt+t: today")
	dayRows := m.data.rows(m.day)
	list := m.taskListFor(dayRows, m.taskFilter(), m.sectionID, m.planning)
	rows := list.rows
	running := m.data.running()
	forecast := outputForRows(m.day, m.now, dayRows, running)
	forecast.Next = nil
	if next := firstPending(rows); next != nil {
		item := formatTask(next, m.now)
		forecast.Next = &item
	}
	summaryLines := strings.Split(renderSummary(forecast, m.now), "\n")
	if m.sectionID != "" && m.mode == "" {
		summaryLines[1], _, _ = strings.Cut(summaryLines[1], " | Day ends ")
	}
	for i, s := range summaryLines {
		if i == 0 && running != nil {
			fmt.Fprintln(&b, runningBand("  ▶ "+s, min(width, 90)))
			if m.mode == modeRecipe && m.recipe.inline && running.ID == m.recipe.target.taskID && (!m.list || taskIndex(rows, running.ID) < 0) {
				m.drawInlineRecipe(line)
			}
			continue
		}
		if i == 1 && strings.Contains(s, " | Day ends ") {
			next, finish, _ := strings.Cut(s, " | Day ends ")
			finish, color := dayEndDisplay(finish, m.dayEndTarget, forecast, m.now.Location())
			remaining := width - runewidth.StringWidth("  Next  | "+finish)
			if remaining < 1 {
				b.WriteString("  " + color + runewidth.Truncate(finish, max(0, width-2), "…") + "\x1b[0m\n")
				continue
			}
			next = runewidth.Truncate(strings.TrimPrefix(next, "Next "), remaining, "...")
			b.WriteString("  \x1b[2mNext " + next + "\x1b[0m | " + color + finish + "\x1b[0m\n")
		} else {
			b.WriteString("  \x1b[36;1m" + runewidth.Truncate(s, max(1, width-2), "…") + "\x1b[0m\n")
		}
	}
	fmt.Fprintln(&b, m.dayProgress(width, dayRows))
	if t := running; t != nil && len(t.Sessions) > 0 {
		details := "  Started " + timeLabel(t.Sessions[0].Start, m.day, m.now.Location()) + " | Est. " + estimateLabel(t.Minutes)
		if t.Project != "" && !(m.list && m.mode == "") {
			details += " | Project " + terminalText(t.Project, false)
		}
		line(details)
		if bar := estimateProgress(t, m.now, width); bar != "" {
			fmt.Fprintln(&b, "  "+bar)
		}
	}
	line(strings.Repeat("-", min(width, 90)))
	switch {
	case m.showingRoutines():
		m.drawRoutines(&b, line, headerLine, width)
	case m.mode == modeCommand:
		m.renderCommandMode(&b, line, list, width)
	default:
		m.renderTaskList(&b, line, headerLine, list, rows, dayRows, forecast, width)
	}
	if m.notice != "" {
		line("  " + m.notice)
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m terminal) drawListFilter(b *strings.Builder, line func(string), view uiMode, query string, matches, width int) {
	if m.searching(view) {
		input, _ := m.commandLine(width)
		if hint := fmt.Sprintf("  %d matches | Enter apply · Esc cancel", matches); ansi.StringWidth(input)+ansi.StringWidth(hint) <= width {
			input += hint
		}
		fmt.Fprintln(b, input)
	} else if query != "" {
		line(fmt.Sprintf("  %d matches | / edit · Esc clear | Filter: %s", matches, query))
	}
}

// renderCommandMode draws the command/search input line together with whatever
// context it currently shows: an in-progress edit, an argument hint, or
// completion suggestions.
func (m terminal) renderCommandMode(b *strings.Builder, line func(string), list taskList, width int) {
	line("  " + commandUsage(m.input))
	words := strings.Fields(m.input)
	commandName := ""
	if len(words) > 0 {
		commandName = normalizeProjectCommand(words[0])
	}
	selectedInput := len(words) >= 2 && words[1] == "@"
	categoryInput := commandName == "category" || commandName == "routine-category"
	var routineWords []string
	if edit := m.fieldEdit; edit != nil && selectedInput && commandName == edit.field {
		line(fmt.Sprintf("  Set %s on %d task(s) | - clears | Esc cancels", edit.field, len(edit.ids)))
		shown := min(len(edit.titles), max(1, m.room()-2))
		for _, name := range edit.titles[:shown] {
			line("  > " + name)
		}
		if shown < len(edit.titles) {
			line(fmt.Sprintf("  … and %d more", len(edit.titles)-shown))
		}
	} else {
		if len(words) >= 2 && words[0] == "routine" {
			routineWords = words
		}
		if len(words) >= 2 && (words[0] == "routine-estimate" || words[0] == "routine-at") {
			if r, ok := m.data.Routines[words[1]]; ok {
				name := categoryTitle(r.Title, r.Category)
				if words[0] == "routine-at" {
					line("  " + scheduledStartPrefix(r.ScheduledStart) + name)
				} else {
					line("  " + name + " | Est. " + estimateLabel(r.Minutes))
				}
			}
		}
		if selectedInput && commandName != "add" && commandName != "routine-project" {
			target := m.targetIn(list)
			if commandName == "set-end" && m.endEdit != nil {
				target = m.endEdit
			}
			if target != nil {
				m.renderCommandTarget(line, target)
				if r, ok := m.data.Routines[target.RoutineID]; words[0] == "routine" && ok && r.FirstDay != "" {
					line("    Routine starts " + r.FirstDay)
				}
			} else {
				line("  @ No task selected.")
			}
		}
	}
	command, _ := m.commandLine(width)
	fmt.Fprintln(b, command)
	if source := m.addSuggestionSource(m.input); source != nil {
		var fields []string
		if source.Category != "" {
			fields = append(fields, "Category "+source.Category)
		}
		if source.Project != "" {
			fields = append(fields, "Project "+source.Project)
		}
		line("  " + strings.Join(fields, " | "))
	}
	if categoryInput {
		line("  💼 work / 仕事 · 🏠 home / 家事 · 🎨 hobby / 趣味 · 📚 study / 学習")
		line("  ☕ rest / 休憩 · 🍖 meal / 食事 · 👪 family / 家族 | - clears")
	}
	matches := m.inputSuggestions()
	if len(routineWords) > 0 {
		if preview := m.routineInputPreview(routineWords); preview != "" {
			line("  Preview: " + preview)
		} else if len(matches) == 0 && len(routineWords) == 3 {
			line("  Frequency examples: daily/2 · mon,wed · weekly:1:tue · monthly:2:tue")
		}
		line("  Optional: estimate in minutes, then from YYYY-MM-DD")
	}
	if len(matches) > 0 {
		projectInput := m.isProjectInput()
		switch {
		case len(routineWords) > 0:
			line("  Up/Down select | Tab inserts frequency | Enter saves")
		case projectInput:
			line("  Up/Down select | Enter saves | Tab completes")
		default:
			line("  Tab completes | Up/Down select")
		}
		for i, name := range matches {
			marker := "    "
			if (!projectInput || m.suggestionActive) && i == m.suggestion%len(matches) {
				marker = "  > "
			}
			line(marker + name.label)
		}
	}
}

func (m terminal) renderCommandTarget(line func(string), target *task) {
	line("  @ " + title(target))
	if len(target.Sessions) > 0 {
		line(fmt.Sprintf("    %s | Actual %s | Est. %s", target.Day, duration(elapsed(target, m.now)), estimateLabel(target.Minutes)))
	}
}

// renderTaskList draws the normal-mode footer hint and, when the task list is
// open, the section headers, column header, and rows themselves.
func (m terminal) renderTaskList(b *strings.Builder, line func(string), headerLine func(string), list taskList, rows, dayRows []*task, forecast output, width int) {
	if m.mode == modeRecipe && m.recipe.inline {
		line("  Recipe · j/k select · Space check · n note · i edit · a add · rr close")
	} else {
		line("  s start/finish | :recipe | n note | l list | L section | t timeline | a add | ? help | q quit")
	}
	if !m.list {
		return
	}
	query := m.taskFilter()
	filtered := query != "" || m.planning
	var fullDay *taskList
	fullDayList := func() taskList {
		if !filtered && m.sectionID == "" {
			return list
		}
		if fullDay == nil {
			full := m.taskListFor(dayRows, "", "", false)
			fullDay = &full
		}
		return *fullDay
	}
	visibleCapacity := m.sectionCapacityForView(fullDayList, filtered)
	if s, ok := sectionByID(m.app.sections, m.sectionID); ok {
		for _, text := range sectionHeaderLines(s, visibleCapacity(s, rows), width) {
			headerLine(text)
		}
	}
	const fixedColumns = 56
	const forecastWidth = 12 // Also fits a date when the estimate crosses midnight.
	otherColumns := fixedColumns
	forecastHeader := ""
	var starts map[string]startForecast
	running := m.data.running()
	if m.day == m.now.Format(dateLayout) && width >= fixedColumns+forecastWidth+2+8 {
		otherColumns += forecastWidth + 2
		forecastHeader = fmt.Sprintf("%-*s  ", forecastWidth, "FORECAST")
		if forecast.Available {
			starts = expectedStarts(fullDayList().rows, running, m.now)
		}
	}
	titleWidth := max(8, min(60, width-otherColumns))
	line(fmt.Sprintf("  %-7s  %-*s     EST  %s%-11s  %-11s  ELAPSED", "STATE", titleWidth, "TASK", forecastHeader, "START", "END"))
	m.drawListFilter(b, line, "", query, len(rows), width)
	if len(rows) == 0 {
		if query != "" {
			line("  No matching tasks.")
		} else if m.sectionID != "" {
			line("  No tasks in this section.")
		} else if m.planning {
			line("  No remaining tasks. Press a to add.")
		}
	}
	list.draw(m.offset, m.room(), width, headerLine, func(i int, task *task) {
		projectLabel := ""
		if task.Project != "" {
			projectLabel = "◆"
		}
		forecastColumn := ""
		if forecastHeader != "" {
			label := ""
			if task.State == "pending" && len(task.Sessions) == 0 {
				label = "—"
				if start, ok := starts[task.ID]; ok {
					label = forecastLabel(task, start, forecastWidth, m.now.Location())
				}
			}
			forecastColumn = fmt.Sprintf("%-*s  ", forecastWidth, label)
		}
		text := row(task, m.day, m.now, titleWidth, title(task), projectLabel, forecastColumn)
		prefix := "  "
		if i == m.selected {
			prefix = "> "
		}
		doneForeground := ""
		switch {
		case m.sectionID != "" && task.State == "running":
			fmt.Fprintln(b, runningBand(prefix+text, min(width, 90)))
		case task.State == "done":
			doneForeground = "\x1b[38;5;245"
			background := ""
			if m.sectionID != "" && i == m.selected {
				doneForeground = "\x1b[38;5;249"
				background = ";48;5;237"
			}
			fmt.Fprintln(b, doneForeground+background+"m"+ansi.Truncate(prefix+text, width, "…")+"\x1b[0m")
		case m.sectionID != "" && i == m.selected:
			fmt.Fprintln(b, "\x1b[38;5;252;48;5;237m"+ansi.Truncate(prefix+text, width, "…")+"\x1b[0m")
		case task.State == "running":
			fmt.Fprintln(b, "\x1b[1;36m"+ansi.Truncate(prefix+text, width, "…")+"\x1b[0m")
		default:
			line(prefix + text)
		}
		if i == m.selected {
			var details []string
			if task.RoutineID != "" {
				if routine, ok := m.data.Routines[task.RoutineID]; ok {
					details = append(details, "Routine · "+routine.repeatLabel())
				} else {
					details = append(details, "Former routine")
				}
			}
			if task.Project != "" {
				details = append(details, "Project "+task.Project)
			}
			if len(task.Recipe) > 0 {
				details = append(details, fmt.Sprintf("Recipe %d/%d", checkedRecipeSteps(task.Recipe), len(task.Recipe)))
			}
			if len(details) > 0 {
				detail := "           └ " + strings.Join(details, " │ ")
				if doneForeground != "" {
					detail = runewidth.Truncate(terminalText(detail, false), max(1, width), "…")
					fmt.Fprintln(b, doneForeground+"m"+detail+"\x1b[0m")
				} else {
					line(detail)
				}
			}
		}
		if m.mode == modeRecipe && m.recipe.inline && task.ID == m.recipe.target.taskID {
			m.drawInlineRecipe(line)
		}
	}, visibleCapacity)
	if m.mode == modeRecipe && m.recipe.inline {
		if t := m.recipe.target.task(m.data); t != nil {
			if _, ok := m.data.Routines[t.RoutineID]; ok {
				line("  R edit original routine")
			}
		}
		return
	}
	line("  j/k select | :recipe | f focus | J/K move | P project | b section | / filter | yy copy | dd cut | p paste | U undo")
}

func runningBand(text string, width int) string {
	text = ansi.Truncate(text, width, "…")
	return "\x1b[1;97;48;5;24m" + text + strings.Repeat(" ", max(0, width-ansi.StringWidth(text))) + "\x1b[0m"
}

func (m terminal) notePanelWidth() int {
	width := m.width
	if width == 0 {
		width = 80
	}
	return min(68, width-4)
}

// renderNote draws a centered panel over the existing screen. The top timer
// stays visible in normal terminal sizes.
func (m terminal) renderNote(width int) (string, *tea.Cursor) {
	task := m.noteTask()
	height := m.height
	if height == 0 {
		height = 24
	}
	if task == nil {
		return m.render(width), nil
	}
	if width < 24 || height < 11 {
		return "  Enlarge terminal for notes | Esc closes", nil
	}
	panelWidth := m.notePanelWidth()
	contentWidth := panelWidth - 4
	box := func(text, style string) string {
		text = ansi.Truncate(text, contentWidth, "…")
		padding := strings.Repeat(" ", max(0, contentWidth-ansi.StringWidth(text)))
		return "\x1b[36m│\x1b[0m " + style + text + "\x1b[0m" + padding + " \x1b[36m│\x1b[0m"
	}
	border := func(left, right string) string {
		return "\x1b[36m" + left + strings.Repeat("─", panelWidth-2) + right + "\x1b[0m"
	}
	panel := []string{border("╭", "╮"), box("Note  /  "+title(task), "\x1b[1;36m"), border("├", "┤")}
	for _, row := range strings.Split(m.note.history.View(), "\n") {
		panel = append(panel, box(row, ""))
	}
	panel = append(panel, border("├", "┤"))
	inputRow := len(panel)
	for _, row := range strings.Split(m.note.draft.View(), "\n") {
		panel = append(panel, box(row, ""))
	}
	hint := "Enter save | Ctrl+n newline | Ctrl+w h history | Esc"
	if m.note.historyFocus {
		hint = "j/k select | e edit | dd delete | Ctrl+w l editor"
	}
	if m.note.editing >= 0 && !m.note.historyFocus {
		hint = "Editing comment | Enter save | Ctrl+n newline | Esc"
	}
	if m.notice != "" && m.notice != "Saved" {
		hint = terminalText(m.notice, false)
	}
	panel = append(panel, box(hint, "\x1b[2m"), border("╰", "╯"))
	m.mode, m.notice = "", ""
	background := strings.Split(m.render(width), "\n")
	top := max(3, (height-len(panel))/2)
	left := (width - panelWidth) / 2
	for len(background) < top+len(panel) {
		background = append(background, "")
	}
	for i, text := range panel {
		original := background[top+i]
		before := ansi.Cut(original, 0, left)
		before += strings.Repeat(" ", max(0, left-ansi.StringWidth(before)))
		after := ansi.Cut(original, left+panelWidth, width)
		after = strings.Repeat(" ", max(0, min(1, width-left-panelWidth-ansi.StringWidth(after)))) + after
		background[top+i] = before + "\x1b[0m" + text + after
	}
	cursor := m.note.draft.Cursor()
	if cursor != nil {
		cursor.Position.X += left + 2
		cursor.Position.Y += top + inputRow
		cursor.Shape = tea.CursorBar
	}
	return strings.Join(background, "\n"), cursor
}
