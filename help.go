package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const cliHelp = `TC4T — TaskChute for Terminal

USAGE
  go run . [OPTIONS] [COMMAND [ARGUMENTS]]
  Run without a command, or use shell, to open the interactive terminal UI.

OPTIONS (before the command)
  --day YYYY-MM-DD   Select a task date (default: today).
  --data PATH        Use a specific tasks.json file.
  --json             Return structured output for task and routine commands.

FIND TASK AND ROUTINE IDS
  ls shows task ID prefixes. You can use a prefix if it matches only one task.
  --json ls includes full task IDs, each task's routine_id, and routine IDs.
  Commands that edit a routine take its full routine ID, found in routines[].id.
  Example: go run . --day 2026-12-15 --json ls

VIEW AND RUN TASKS
  shell
    Open the interactive terminal UI.
    Example: go run . shell
  ls
    List the selected day's tasks, including estimates and recorded times.
    Example: go run . --day 2026-12-15 ls
  status
    Show the running task, the next task, and the day's expected finish.
    Example: go run . status
  add [MIN] TITLE
    Add a task, optionally with an estimate in minutes.
    Example: go run . add 30 "Review the proposal"
  start [TASK_ID]
    Start the first pending task or the specified task. Switches if one is running.
    Example: go run . start 1a2b3c4d
  done
    Finish the running task.
    Example: go run . done
  interrupt
    Queue the remaining work and start an untitled task.
    Example: go run . interrupt

EDIT TASKS AND TIMES
  mv TASK_ID TITLE
    Change a task's title.
    Example: go run . mv 1a2b3c4d "Review the revised proposal"
  estimate TASK_ID MIN|-
    Set an estimate in minutes. Use - to clear it.
    Example: go run . estimate 1a2b3c4d 45
  category TASK_ID NAME|-
    Set a category. Use - to clear it.
    Example: go run . category 1a2b3c4d work
  project TASK_ID PROJECT|-
    Set a project. Quote names with spaces. Use - to clear it.
    Example: go run . project 1a2b3c4d "Product Design"
  note TASK_ID TEXT
    Append a note to the task.
    Example: go run . note 1a2b3c4d "Confirm the scope at the next review"
  at TASK_ID HHMM|-
    Set a fixed start time for the plan. Use - to clear it.
    Example: go run . at 1a2b3c4d 0930
  set-start TASK_ID [YYYY-MM-DD] HHMM
    Edit the recorded start, or start an unstarted task at that time.
    Example: go run . set-start 1a2b3c4d 0940
  set-end TASK_ID ([YYYY-MM-DD] HHMM | MIN | -)
    Set a recorded end.
    Use 1–3 digits for minutes from the start of the last interval.
    Use - to reopen the last interval of a completed task.
    Example: go run . set-end 1a2b3c4d 20
    Example: go run . --day 2026-12-15 set-end 1a2b3c4d 2026-12-16 0010
  reset TASK_ID
    Clear all recorded times and return the task to Pending.
    Example: go run . reset 1a2b3c4d

ORGANIZE THE LIST
  section TASK_ID SECTION|-
    Assign a task to a section by its configured ID. Use - to clear it.
    Example: go run . section 1a2b3c4d morning
  move TASK_ID before|after OTHER_TASK_ID
    Reorder one pending task relative to another.
    Example: go run . move 1a2b3c4d after 5e6f7a8b
  cut TASK_ID...
    Cut tasks. Unstarted tasks can be pasted on another date.
    Example: go run . cut 1a2b3c4d 5e6f7a8b
  paste [after TASK_ID | section SECTION]
    Paste cut tasks at the end, after a pending task, or in a section.
    Example: go run . --day 2026-12-15 paste section morning
  delete TASK_ID...
    Delete one or more tasks from the list.
    Example: go run . delete 1a2b3c4d
  undo-delete
    Restore the latest deletion or cut on the selected date.
    Example: go run . --day 2026-12-15 undo-delete

MANAGE ROUTINES
  routine TASK_ID REPEAT [MIN] [from YYYY-MM-DD]
    Create a routine from a completed task with a time log, or edit its routine.
    Example: go run . routine 1a2b3c4d weekday 15 from 2026-12-15
    Repeat examples: daily, daily/2, weekday, holiday, mon,wed,
                     weekly:1:tue, monthly:1, monthly:2:tue
    Add /N to a daily, weekday, weekday-list, or monthly rule to repeat every N.
  routine-at ROUTINE_ID HHMM|-
    Set the fixed start time for future occurrences. Use - to clear it.
    Example: go run . routine-at ROUTINE_ID 0930
  routine-estimate ROUTINE_ID MIN|-
    Set the default estimate for future occurrences. Use - to clear it.
    Example: go run . routine-estimate ROUTINE_ID 15
  routine-category ROUTINE_ID NAME|-
    Set the default category for future occurrences. Use - to clear it.
    Example: go run . routine-category ROUTINE_ID work
  routine-project ROUTINE_ID PROJECT|-
    Set the default project for future occurrences. Use - to clear it.
    Example: go run . routine-project ROUTINE_ID "Product Design"
  routine-section ROUTINE_ID SECTION|-
    Set the default section for future occurrences. Use - to clear it.
    Example: go run . routine-section ROUTINE_ID morning
  routine-move ROUTINE_ID up|down
    Move a routine up or down in the routine order.
    Example: go run . routine-move ROUTINE_ID up
  routine-delete ROUTINE_ID
    Stop generating tasks from a routine and keep the saved tasks.
    Example: go run . routine-delete ROUTINE_ID

IMPORT AND BACK UP
  import-python PATH
    Import TaskChute JSON into a new data file.
    Example: go run . --data ./imported-tasks.json import-python ./old-tasks.json
  backup
    Commit and push tasks.json in its dedicated Git checkout.
    Example: go run . backup
    In the interactive terminal UI, enter :backup.
  restore-backup
    Pull a newer backup into a checkout with an unchanged tasks.json.
    Example: go run . restore-backup

ALIASES
  code and routine-code still work as aliases for project and routine-project.`

type commandGuide struct{ syntax, hint string }

var commandGuides = []commandGuide{
	{"recipe [@|ID]", "Show task steps."},
	{"recipe-edit [@|ID]", "Edit the selected task or routine recipe."},
	{"add [MIN] TITLE", "add Read  /  add 15 Read"},
	{"bulk", "Enter or paste tasks and fixed appointments, one per line."},
	{"fit", "Carry unfinished tasks into the current section and fit around fixed appointments."},
	{"fit-report", "Show timing and section warnings from the latest Auto Fit."},
	{"fit-undo", "Undo the latest Auto Fit in this session."},
	{"start [ID]", "Start next or by ID. Switches from running work if needed."},
	{"interrupt", "Queue remaining work and start an untitled task."},
	{"done", "Finish the running task."},
	{"plan", "Show remaining tasks. Esc returns to the full list."},
	{"ls", "Show today's task list."},
	{"status", "Show the focus view."},
	{"mv @ TITLE", "mv @ Read a chapter"},
	{"rename @ TITLE", "Alias for mv."},
	{"estimate @ MIN|-", "estimate @ 15  /  - clears"},
	{"category @ NAME|-", "work / home / hobby / rest / meal / family / - clears"},
	{"project [@|ID] PROJECT|-", "Use project @ HubSpot Design for spaces / - clears"},
	{"project-note [PATH.md]", "Open in Vim; supply a path to link or create a note."},
	{"note @ TEXT", "note @ Finished the first draft"},
	{"at @ HHMM|-", "Set a fixed start / - clears"},
	{"set-start @ [YYYY-MM-DD] HHMM", "set-start @ 0930 or set-start @ 2026-12-01 0930"},
	{"set-end @ ([YYYY-MM-DD] HHMM | MIN | -)", "20 = 20 min from last interval's start"},
	{"reset @", "Clear recorded times and return to Pending."},
	{"move @ before|after ID", "Reorder a pending task."},
	{"routine @ REPEAT [MIN] [from YYYY-MM-DD]", "routine @ daily from 2026-12-15"},
	{"routine-move @|ID up|down", "Change the routine order."},
	{"routine-delete @|ID", "Stop generating tasks from the routine and keep saved tasks."},
	{"section @ SECTION|-", "Assign a task to a section / - clears."},
	{"routine-at @|ID HHMM|-", "Set the fixed start for new occurrences / - clears."},
	{"routine-estimate-all", "Preview and select routine estimate updates (routine list)."},
	{"routine-estimate @|ID MIN|-", "Set the default estimate for new occurrences / - clears."},
	{"routine-section @|ID SECTION|-", "Set the default section for a routine / - clears."},
	{"routine-category @|ID NAME|-", "Set the default category for a routine / - clears."},
	{"routine-project @|ID PROJECT|-", "Set the default project for a routine / - clears."},
	{"delete ID...", "Delete tasks together."},
	{"paste [after ID|section ID]", "Move the cut tasks to this day."},
	{"undo-delete", "Restore the latest deletion."},
	{"routines", "Open the routine list."},
	{"backup", "Commit and push the active data file."},
	{"help", "Open keyboard and command help."},
}

func commandUsage(input string) string {
	words := strings.Fields(input)
	if len(words) == 0 {
		return "Type a command, e.g. add 15 Read"
	}
	for _, guide := range commandGuides {
		name, _, _ := strings.Cut(guide.syntax, " ")
		if normalizeProjectCommand(name) == normalizeProjectCommand(words[0]) {
			return guide.syntax + "    " + guide.hint
		}
	}
	return "Type help for commands"
}

var helpLines = func() []string {
	lines := []string{
		"TASKS",
		"  s / Enter   Start at the last end today, or finish now", "  Alt+s       Start now", "              Starting another task queues remaining work", "              On Done, start a copy", "  I           Interrupt with an untitled task", "  a           Add a task", "  n           Open task notes", "  O           Open selected task or routine project note in Vim",
		"", "LIST", "  l           Toggle task list", "  t           Open timeline", "  j / k       Select next / previous", "  J / K       Move a pending task across rows or sections", "  g / G       First / last task",
		"  f           Jump to the running task or first unstarted task in this or a later section",
		"  FORECAST    Estimated start in today's task order (? = unknown work omitted)",
		"  /           Filter tasks or routines by title or project", "              Enter applies, Esc cancels or clears", "  dd / 3dd    Cut one / three tasks", "  yy / 3yy    Copy one / three tasks without execution history", "  p           Paste copied or cut tasks after selection", "  U           Undo latest deletion",
		"  L           Toggle current section (Esc to close)", "  b           Choose a section for the task or routine",
		"  v then J/K  Reorder routines or move them across sections",
		"  v then P    Set the default project for a routine",
		"  v then e    Edit the routine estimate",
		"  v then T    Edit the routine fixed start",
		"  v then dd / 3dd   Cut one / three routines", "  yy / 3yy    Copy one / three routines", "  p / U       Paste routines / restore latest cut in this session",
		"  R           Create from a completed log or edit a repeat rule",
		"              weekly:1:tue, daily/2, monthly:2:tue",
		"", "EDIT", "  mv          Rename the selected task", "  at          Set or clear the selected task's fixed start", "  e           Edit estimate", "  S / F       Edit start / end time (F edits the last interval and accepts minutes)", "  [count]c    Set category", "  [count]P    Set project in task list", "  u           Reset to Pending (press twice if time is recorded)",
		"", "NAVIGATION", "  R / v       Set routine / view routines", "  Alt+h/l     Previous / next day", "  Alt+t       Return to today", "  : or i      Enter a command", "  q           Quit",
		"", "RECIPES",
		"  rr / re     Toggle recipe / edit recipe",
		"  Space       Check a step",
		"  n / l / L   Open notes / toggle task list / toggle section while viewing steps",
		"  a / Enter   Add / rename a step in the editor",
		"  J/K / dd    Move / delete a step in the editor",
		"  R           In the task recipe editor, copy steps to its routine and edit",
		"", "COMMANDS   @ = selected task, or selected routine in the routine list",
		"  Home/End    Jump to start/end of input",
	}
	for _, guide := range commandGuides {
		lines = append(lines, "  "+guide.syntax)
	}
	return lines
}()

func (m terminal) helpRows() int {
	height := m.height
	if height == 0 {
		height = 24
	}
	return max(1, height-2)
}

func (m terminal) helpView(width int) string {
	rows := m.helpRows()
	first := min(m.helpOffset, max(0, len(helpLines)-rows))
	lines := []string{fmt.Sprintf("HELP   %d-%d / %d", first+1, min(first+rows, len(helpLines)), len(helpLines))}
	lines = append(lines, helpLines[first:min(first+rows, len(helpLines))]...)
	lines = append(lines, "j/k scroll   Esc close")
	for i, line := range lines {
		line = ansi.Truncate(line, width, "…")
		if i == 0 || (i < len(lines)-1 && line != "" && !strings.HasPrefix(line, " ")) {
			line = "\x1b[1;36m" + line + "\x1b[0m"
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}
