package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestTransaction(t *testing.T) {
	repo := repository{filepath.Join(t.TempDir(), "tasks.json")}
	app := application{store: repo}
	now := time.Now()
	day := now.Format(dateLayout)
	errs := make(chan error, 8)
	for range cap(errs) {
		go func() { _, err := app.execute(t.Context(), day, "add", []string{"test"}, now); errs <- err }()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.ReadFile(repo.path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := app.execute(t.Context(), day, "status", nil, now)
	if err != nil || len(s.Tasks) != cap(errs) {
		t.Fatal("lost update", err)
	}
	if _, err := app.execute(t.Context(), day, "delete", []string{s.Tasks[0].ID, "missing"}, now); err == nil {
		t.Fatal("expected invalid id")
	}
	after, err := os.ReadFile(repo.path)
	if err != nil || string(after) != string(before) {
		t.Fatal("failed command changed data", err)
	}
}

func TestCanceledUpdateDiscardsMutations(t *testing.T) {
	repo := repository{path: filepath.Join(t.TempDir(), "tasks.json")}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := repo.update(ctx, func(s *state) error {
		s.Tasks = append(s.Tasks, &task{ID: "not-saved"})
		cancel()
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled update returned %v", err)
	}
	if _, err := os.Stat(repo.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled update wrote a snapshot: %v", err)
	}
	app := application{store: repo}
	now := time.Now()
	if _, err := app.execute(ctx, now.Format(dateLayout), "ls", nil, now); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read returned %v", err)
	}
}

func TestSuggestions(t *testing.T) {
	estimate := 29.5
	m := terminal{day: "2026-11-20", input: "add 15 re", data: &state{Tasks: []*task{
		{Title: "Read"}, {Title: "read", Minutes: &estimate, Category: "family", Project: "Family Time"}, {Title: "Review"}, {Title: "Removed", Deleted: true}, {Title: "Reserved", Day: "2027-01-01"},
	}}}
	history := m.data
	matches := m.addSuggestions()
	if len(matches) != 2 || matches[0].label != "Review" || matches[1].label != "read · 30m" {
		t.Fatal(matches)
	}
	m.edit(tea.KeyPressMsg{Code: tea.KeyDown})
	m.edit(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.input != "add 15 read" {
		t.Fatal(m.input)
	}
	repo := repository{filepath.Join(t.TempDir(), "tasks.json")}
	m.app = application{store: repo}
	m.mode = "command"
	if view := m.render(100); !strings.Contains(view, "Category family | Project Family Time") {
		t.Fatal("missing suggestion metadata preview")
	}
	m.edit(tea.KeyPressMsg{Code: tea.KeyEnter})
	saved, err := repo.load(t.Context())
	if err != nil || len(saved.Tasks) != 1 {
		t.Fatal("registration failed", err)
	}
	task := saved.Tasks[0]
	if task.Title != "read" || task.Minutes == nil || *task.Minutes != 15 ||
		task.Category != "family" || task.Project != "Family Time" {
		t.Fatal(task)
	}
	m.data = history
	for _, tc := range []struct{ input, want string }{
		{"add rea", "add 30 read"},
		{"add - rea", "add - read"},
		{"add rev", "add Review"},
	} {
		m.input, m.inputCursor = tc.input, len(tc.input)
		m.edit(tea.KeyPressMsg{Code: tea.KeyTab})
		if m.input != tc.want {
			t.Errorf("completing %q produced %q, want %q", tc.input, m.input, tc.want)
		}
	}
}

func TestCommandCursorEditsAndSavesMultibyteInput(t *testing.T) {
	now := time.Now()
	repo := repository{filepath.Join(t.TempDir(), "tasks.json")}
	m := terminal{app: application{store: repo}, data: &state{}, now: now, day: now.Format(dateLayout), width: 16}
	update := func(msg tea.Msg) {
		t.Helper()
		next, _ := m.Update(msg)
		m = next.(terminal)
	}
	update(tea.KeyPressMsg{Code: ':', Text: ":"})
	update(tea.PasteMsg{Content: "add 15 長いタスク"})
	cursor := m.View().Cursor
	if cursor == nil || cursor.Position.X >= m.width {
		t.Fatalf("end cursor outside command viewport: %+v", cursor)
	}
	if cursor.Shape != tea.CursorBar {
		t.Fatalf("command cursor shape = %v, want bar", cursor.Shape)
	}
	update(tea.KeyPressMsg{Code: tea.KeyHome})
	update(tea.KeyPressMsg{Code: tea.KeyRight})
	cursor = m.View().Cursor
	if cursor == nil || cursor.Position.X != 5 {
		t.Fatalf("cursor didn't move within the command: %+v", cursor)
	}
	update(tea.KeyPressMsg{Code: tea.KeyEnd})
	update(tea.KeyPressMsg{Code: tea.KeyLeft})
	update(tea.KeyPressMsg{Code: tea.KeyDelete})
	update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	update(tea.PasteMsg{Content: "イトル"})
	update(tea.KeyPressMsg{Code: tea.KeyEnter})
	saved, err := repo.load(t.Context())
	if err != nil || len(saved.Tasks) != 1 || saved.Tasks[0].Title != "長いタイトル" {
		t.Fatalf("edited command was not saved: %+v, %v", saved, err)
	}
}

func TestInvalidSnapshot(t *testing.T) {
	for _, task := range []string{"null", `{"id":"a","state":"running"}`} {
		if _, err := decodeState([]byte(`{"schema":1,"tasks":[` + task + `]}`)); err == nil {
			t.Fatal("accepted", task)
		}
	}
}

func TestStartDoneTaskCreatesNewRun(t *testing.T) {
	now := time.Now()
	day := now.Format(dateLayout)
	started := now.Add(-time.Hour)
	ended := now.Add(-time.Minute)
	minutes := 30.0
	original := &task{
		ID: "original", Day: day, Title: "Read", State: "done", Minutes: &minutes,
		Project: "PJ-042", Category: "work", SectionID: "morning", RoutineID: "routine-1",
		Sessions: []session{{Start: started, End: &ended}}, Notes: []note{{Text: "finished a chapter"}},
	}
	s := &state{Tasks: []*task{original}}
	if err := s.apply(day, "start", []string{original.ID}, now, nil); err != nil {
		t.Fatal(err)
	}
	if len(s.Tasks) != 2 {
		t.Fatalf("got %d tasks", len(s.Tasks))
	}
	restarted := s.running()
	if restarted == nil || restarted.ID == original.ID || restarted.Title != original.Title ||
		restarted.Day != day || restarted.Project != original.Project || restarted.Category != original.Category ||
		restarted.SectionID != original.SectionID ||
		restarted.RoutineID != original.RoutineID || restarted.Minutes == nil || *restarted.Minutes != minutes {
		t.Fatalf("incorrect task copy: %+v", restarted)
	}
	if len(restarted.Notes) != 0 || len(restarted.Sessions) != 1 ||
		!restarted.Sessions[0].Start.Equal(now) || restarted.Sessions[0].End != nil {
		t.Fatal("new run inherited old history")
	}
	if original.State != "done" || len(original.Notes) != 1 || len(original.Sessions) != 1 || original.Sessions[0].End == nil {
		t.Fatal("original history changed")
	}
}

func TestRoutineSectionDefaultsAndDailyAssignments(t *testing.T) {
	repo := repository{filepath.Join(t.TempDir(), "tasks.json")}
	app := application{store: repo, sections: []section{
		{ID: "morning", Name: "Morning", Start: "00:00", End: "12:00"},
		{ID: "afternoon", Name: "Afternoon", Start: "12:00", End: "24:00"},
	}}
	now := time.Date(2026, time.November, 20, 9, 0, 0, 0, time.UTC)
	execute := func(day, cmd string, args ...string) *state {
		t.Helper()
		s, err := app.execute(t.Context(), day, cmd, args, now)
		if err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		return s
	}
	const first, second, third = "2026-11-20", "2026-11-21", "2026-11-22"
	taskID := execute(first, "add", "Read").Tasks[0].ID
	if _, err := app.execute(t.Context(), first, "section", []string{taskID, "missing"}, now); err == nil {
		t.Fatal("accepted an unknown section")
	}
	if s := execute(first, "ls"); s.Tasks[0].SectionID != "morning" {
		t.Fatal("failed assignment changed the task")
	}
	execute(first, "section", taskID, "morning")
	if _, err := app.execute(t.Context(), first, "routine", []string{taskID, "daily"}, now); err == nil {
		t.Fatal("created a routine from an unstarted task")
	}
	execute(first, "start", taskID)
	execute(first, "done")
	s := execute(first, "routine", taskID, "daily")
	routineID := s.Order[0]
	if s.Routines[routineID].SectionID != "morning" {
		t.Fatal("new routine did not inherit the source task's section")
	}
	secondTask := execute(second, "ls").rows(second)[0]
	if secondTask.SectionID != "morning" {
		t.Fatal("new occurrence did not inherit the routine's section")
	}
	s = execute(second, "section", secondTask.ID, "-")
	if s.rows(second)[0].SectionID != "" || s.Routines[routineID].SectionID != "morning" {
		t.Fatal("daily assignment did not clear independently of routine")
	}
	s = execute(third, "routine-section", routineID, "afternoon")
	if s.rows(third)[0].SectionID != "afternoon" {
		t.Fatal("new occurrence did not inherit the changed routine section")
	}
	if s.rows(first)[0].SectionID != "morning" || s.rows(second)[0].SectionID != "" {
		t.Fatal("routine assignment changed an existing task")
	}
	saved, err := repo.load(t.Context())
	if err != nil || len(saved.rows(third)) != 0 {
		t.Fatalf("routine edit must not persist generated occurrences: %v", err)
	}
	s = execute(third, "routine-section", routineID, "-")
	if s.Routines[routineID].SectionID != "" || s.rows(third)[0].SectionID != "" {
		t.Fatal("clearing the routine section did not carry over to a new occurrence")
	}
}

func TestRoutineProjectIsInheritedByNewTasks(t *testing.T) {
	repo := repository{filepath.Join(t.TempDir(), "tasks.json")}
	app := application{store: repo}
	now := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	const first, second, third, fourth = "2026-11-20", "2026-11-21", "2026-11-22", "2026-11-23"
	execute := func(day, cmd string, args ...string) *state {
		t.Helper()
		s, err := app.execute(t.Context(), day, cmd, args, now)
		if err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		return s
	}
	id := execute(first, "add", "Read").Tasks[0].ID
	execute(first, "project", id, "PJ-042")
	execute(first, "start", id)
	execute(first, "done")
	routineID := execute(first, "routine", id, "daily").Order[0]
	next := execute(second, "ls").rows(second)[0]
	if next.Project != "PJ-042" {
		t.Fatalf("generated task has project %q", next.Project)
	}
	execute(second, "rename", next.ID, "Read tomorrow")
	if _, err := app.execute(t.Context(), first, "routine-project", []string{routineID, "invalid\ncode"}, now); err == nil {
		t.Fatal("accepted a control character in a routine project")
	}
	execute(first, "routine-project", routineID, "PJ 043")
	if got := execute(third, "ls").rows(third)[0].Project; got != "PJ 043" {
		t.Fatalf("generated task did not inherit updated project: %q", got)
	}
	if got := execute(second, "ls").rows(second)[0].Project; got != "PJ-042" {
		t.Fatalf("updating routine project changed a saved task: %q", got)
	}
	execute(first, "routine-project", routineID, "-")
	if got := execute(fourth, "ls").rows(fourth)[0].Project; got != "" {
		t.Fatalf("generated task did not inherit cleared project: %q", got)
	}
}

func TestProjectCommandsAcceptLegacyAliases(t *testing.T) {
	repo := repository{path: filepath.Join(t.TempDir(), "tasks.json")}
	app := application{store: repo}
	now := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	day := now.Format(dateLayout)
	execute := func(cmd string, args ...string) *state {
		t.Helper()
		s, err := app.execute(t.Context(), day, cmd, args, now)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := execute("add", "First").Tasks[0].ID
	second := execute("add", "Second").Tasks[1].ID
	if got := execute("code", first, "Legacy project").Tasks[0].Project; got != "Legacy project" {
		t.Fatalf("code alias set project = %q", got)
	}
	s := execute("batch-code", "Batch project", first, second)
	if s.Tasks[0].Project != "Batch project" || s.Tasks[1].Project != "Batch project" {
		t.Fatal("batch-code alias did not update both projects")
	}
	execute("start", second)
	execute("done")
	routineID := execute("routine", second, "daily").Tasks[1].RoutineID
	if got := execute("routine-code", routineID, "Routine project").Routines[routineID].Project; got != "Routine project" {
		t.Fatalf("routine-code alias set project = %q", got)
	}
}

func TestMoveSectionUpdatesPlacementAndOrderTogether(t *testing.T) {
	repo := repository{filepath.Join(t.TempDir(), "tasks.json")}
	app := application{store: repo, sections: []section{
		{ID: "morning", Name: "Morning", Start: "00:00", End: "12:00"},
		{ID: "afternoon", Name: "Afternoon", Start: "12:00", End: "18:00"},
		{ID: "evening", Name: "Evening", Start: "18:00", End: "24:00"},
	}}
	now := time.Date(2026, time.November, 20, 9, 0, 0, 0, time.UTC)
	day := now.Format(dateLayout)
	if err := repo.save(&state{Schema: 1, Tasks: []*task{
		{ID: "afternoon-task", Day: day, State: "pending", SectionID: "afternoon"},
		{ID: "movable", Day: day, State: "pending", SectionID: "morning"},
		{ID: "older-setting", Day: day, State: "pending", SectionID: "removed"},
	}}); err != nil {
		t.Fatal(err)
	}
	move := func(sectionID string, position ...string) *state {
		t.Helper()
		s, err := app.execute(t.Context(), day, "move-section", append([]string{"movable", sectionID}, position...), now)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	check := func(s *state, index int, sectionID string, order ...string) {
		t.Helper()
		rows := s.rows(day)
		ids := make([]string, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		if !slices.Equal(ids, order) || rows[index].SectionID != sectionID {
			t.Fatalf("got order %v with placement %q", ids, rows[index].SectionID)
		}
	}
	check(move("afternoon", "before", "afternoon-task"), 0, "afternoon", "movable", "afternoon-task", "older-setting")
	before, err := os.ReadFile(repo.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.execute(t.Context(), day, "move-section", []string{"movable", "morning", "after", "afternoon-task"}, now); err == nil {
		t.Fatal("accepted an anchor from another section")
	}
	after, err := os.ReadFile(repo.path)
	if err != nil || string(after) != string(before) {
		t.Fatal("failed move changed saved placement or order", err)
	}
	check(move("-", "after", "older-setting"), 2, "", "afternoon-task", "older-setting", "movable")
	check(move("evening"), 2, "evening", "afternoon-task", "older-setting", "movable")
}

func TestTaskMovesRejectEndedSections(t *testing.T) {
	repo := repository{filepath.Join(t.TempDir(), "tasks.json")}
	app := application{store: repo, sections: []section{
		{ID: "am", Name: "Morning", Start: "00:00", End: "12:00"},
		{ID: "pm", Name: "Afternoon", Start: "12:00", End: "24:00"},
	}}
	noon := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)
	day := noon.Format(dateLayout)
	tomorrow := noon.AddDate(0, 0, 1).Format(dateLayout)
	if err := repo.save(&state{Schema: 1, Tasks: []*task{
		{ID: "today", Day: day, State: "pending", SectionID: "pm"},
		{ID: "tomorrow", Day: tomorrow, State: "pending", SectionID: "pm"},
	}}); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"section", "move-section"} {
		if _, err := app.execute(t.Context(), day, cmd, []string{"today", "am"}, noon); err == nil {
			t.Fatalf("%s accepted a section at its end time", cmd)
		}
	}
	s, err := repo.load(t.Context())
	if err != nil || s.rows(day)[0].SectionID != "pm" {
		t.Fatalf("blocked placement changed saved state: %v", err)
	}
	if _, err := app.execute(t.Context(), day, "move-section", []string{"today", "am"}, noon.Add(-time.Second)); err != nil {
		t.Fatalf("section before its end should accept movement: %v", err)
	}
	if _, err := app.execute(t.Context(), day, "move-section", []string{"today", "pm"}, noon); err != nil {
		t.Fatalf("should be able to move out of an ended section: %v", err)
	}
	if _, err := app.execute(t.Context(), tomorrow, "section", []string{"tomorrow", "am"}, noon); err != nil {
		t.Fatalf("tomorrow's section should accept placement: %v", err)
	}
}

func TestRoutinePlaceUpdatesDefaultAndOrderTogether(t *testing.T) {
	repo := repository{filepath.Join(t.TempDir(), "tasks.json")}
	app := application{store: repo, sections: []section{{ID: "morning"}, {ID: "afternoon"}, {ID: "evening"}}}
	now := time.Date(2026, time.November, 20, 9, 0, 0, 0, time.UTC)
	day := now.Format(dateLayout)
	if err := repo.save(&state{Schema: 1, Tasks: []*task{}, Order: []string{"movable", "anchor", "older-setting"}, Routines: map[string]routine{
		"movable":       {ID: "movable", SectionID: "morning", FirstDay: day, Days: []string{"fri"}},
		"anchor":        {ID: "anchor", SectionID: "afternoon", FirstDay: day, Days: []string{"fri"}},
		"older-setting": {ID: "older-setting", SectionID: "removed", FirstDay: day, Days: []string{"fri"}},
	}}); err != nil {
		t.Fatal(err)
	}
	place := func(sectionID string, position ...string) *state {
		t.Helper()
		s, err := app.execute(t.Context(), day, "routine-place", append([]string{"movable", sectionID}, position...), now)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	check := func(s *state, sectionID string, order ...string) {
		t.Helper()
		if !slices.Equal(s.Order, order) || s.Routines["movable"].SectionID != sectionID {
			t.Fatalf("got order %v with placement %q", s.Order, s.Routines["movable"].SectionID)
		}
		for _, task := range s.rows(day) {
			if task.RoutineID == "movable" && task.SectionID == sectionID {
				return
			}
		}
		t.Fatal("new occurrence did not inherit routine placement")
	}
	check(place("afternoon", "after", "anchor"), "afternoon", "anchor", "movable", "older-setting")
	before, err := os.ReadFile(repo.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.execute(t.Context(), day, "routine-place", []string{"movable", "morning", "after", "anchor"}, now); err == nil {
		t.Fatal("accepted an anchor from another section")
	}
	after, err := os.ReadFile(repo.path)
	if err != nil || string(after) != string(before) {
		t.Fatal("failed move changed saved default or order", err)
	}
	check(place("-", "after", "older-setting"), "", "anchor", "older-setting", "movable")
	reordered, err := app.execute(t.Context(), day, "routine-place", []string{"older-setting", "-", "after", "movable"}, now)
	if err != nil || reordered.Routines["older-setting"].SectionID != "removed" {
		t.Fatalf("reordering unassigned routines changed the saved section ID: %v", err)
	}
	check(place("evening"), "evening", "anchor", "movable", "older-setting")
	saved, err := repo.load(t.Context())
	if err != nil || len(saved.rows(day)) != 0 {
		t.Fatalf("routine placement must not persist generated occurrences: %v", err)
	}
}

func TestEditEndOfLegacyTask(t *testing.T) {
	now := time.Now()
	day := now.AddDate(0, 0, -1).Format(dateLayout)
	start, err := parseTime(day, "1130", now)
	if err != nil {
		t.Fatal(err)
	}
	firstEnd := start.Add(11 * time.Minute)
	secondStart := start.Add(78 * time.Minute)
	secondEnd := secondStart.Add(time.Minute)
	design := &task{ID: "design", Day: day, State: "done", Sessions: []session{
		{Start: start, End: &firstEnd}, {Start: secondStart, End: &secondEnd},
	}}
	repo := repository{path: filepath.Join(t.TempDir(), "tasks.json")}
	s := &state{Schema: 1, Tasks: []*task{design}}
	if err := repo.save(s); err != nil {
		t.Fatal(err)
	}
	m := terminal{app: application{store: repo}, data: s, now: now, day: day, pinned: true, list: true}
	m = sectionPress(m, 'F', '1', '3', '0', '5', tea.KeyEnter)
	got := m.data.Tasks[0].Sessions
	if m.mode != "" || !got[0].End.Equal(firstEnd) || !got[1].End.Equal(start.Add(95*time.Minute)) {
		t.Fatalf("edit did not update just the last interval: %+v, %s", got, m.notice)
	}
	m = sectionPress(m, 'F', '2', '0', tea.KeyEnter)
	saved, err := repo.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got = saved.Tasks[0].Sessions
	if m.mode != "" || !got[0].End.Equal(firstEnd) || !got[1].End.Equal(secondStart.Add(20*time.Minute)) {
		t.Fatalf("duration did not use the last interval's start: %+v, %s", got, m.notice)
	}
}

func TestStartingLegacyPausedTaskKeepsSeparateHistory(t *testing.T) {
	now := time.Now()
	end := now.Add(-time.Minute)
	original := &task{ID: "old", Day: now.Format(dateLayout), State: "pending",
		Sessions: []session{{Start: end.Add(-time.Hour), End: &end}},
	}
	s := &state{Tasks: []*task{original}}
	if err := s.apply(original.Day, "start", []string{original.ID}, now, nil); err != nil {
		t.Fatal(err)
	}
	restarted := s.running()
	if original.State != "done" || len(original.Sessions) != 1 || !original.Sessions[0].End.Equal(end) {
		t.Fatal("original execution history was changed")
	}
	if restarted == nil || restarted.ID == original.ID || len(restarted.Sessions) != 1 || !restarted.Sessions[0].Start.Equal(now) {
		t.Fatalf("expected a separate running task, got %+v", restarted)
	}
}

func TestReturnToTodayResumesFollowingDate(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)
	repo := repository{path: filepath.Join(t.TempDir(), "tasks.json")}
	m := terminal{app: application{store: repo}, data: &state{}, now: now, day: "2026-11-19", pinned: true}
	next, _ := m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModAlt})
	m = next.(terminal)
	if m.pinned || !strings.Contains(m.render(100), "2026-11-20 (Fri)") {
		t.Fatal("Alt+t did not return to today with the weekday displayed")
	}
	next, _ = m.Update(clockMsg(now.AddDate(0, 0, 1)))
	if got := next.(terminal).day; got != "2026-11-21" {
		t.Fatalf("did not follow the date after returning to today: %s", got)
	}
}

func TestEditOvernightTaskTimes(t *testing.T) {
	now := time.Date(2026, 11, 22, 1, 0, 0, 0, time.UTC)
	task := &task{ID: "overnight", Day: "2026-11-21", State: "pending"}
	s := state{}
	s.Tasks = append(s.Tasks, task)
	edit := func(cmd, value string) {
		t.Helper()
		if err := s.apply(task.Day, cmd, []string{task.ID, value}, now, nil); err != nil {
			t.Fatal(err)
		}
	}
	edit("set-start", "2330")
	edit("set-end", "0030")
	if task.State != "done" || len(task.Sessions) != 1 || task.Sessions[0].End == nil || !task.Sessions[0].Start.Equal(now.Add(-90*time.Minute)) || !task.Sessions[0].End.Equal(now.Add(-30*time.Minute)) {
		t.Fatalf("unexpected overnight interval: %+v", task)
	}
	edit("set-end", "-")
	if task.State != "running" || len(task.Sessions) != 1 || task.Sessions[0].End != nil {
		t.Fatalf("expected the same interval to resume: %+v", task)
	}
	if err := s.apply(task.Day, "set-end", []string{task.ID, "120"}, now, nil); err == nil || task.Sessions[0].End != nil {
		t.Fatal("a duration ending in the future must leave the interval open")
	}
	edit("set-end", "45")
	if task.State != "done" || task.Sessions[0].End == nil || !task.Sessions[0].End.Equal(now.Add(-45*time.Minute)) {
		t.Fatalf("expected the duration to cross midnight: %+v", task)
	}
}

func TestInterruptRemainingWork(t *testing.T) {
	now := time.Now()
	day := now.Format(dateLayout)
	minutes := 30.0
	original := &task{ID: "work", Title: "Code", Day: day, State: "running", Minutes: &minutes, Project: "abc", Notes: []note{{Text: "history"}}, Sessions: []session{{Start: now.Add(-12 * time.Minute)}}}
	s := state{Tasks: []*task{{ID: "later", Day: day, State: "pending"}, original}}
	if err := s.apply(day, "interrupt", nil, now, nil); err != nil {
		t.Fatal(err)
	}
	rest := firstPending(s.rows(day))
	if original.State != "done" || !original.Sessions[0].End.Equal(now) || rest.Project != "abc" || rest.Title != "Code" || *rest.Minutes != 18 || len(rest.Sessions)+len(rest.Notes) != 0 {
		t.Fatal("incorrect remaining work")
	}
	running := s.running()
	if running == nil || running.Title != "" || title(running) != "(untitled)" || !running.Sessions[0].Start.Equal(now) {
		t.Fatal("missing untitled task")
	}
	if err := s.apply(day, "rename", []string{running.ID, "Call"}, now, nil); err != nil || running.Title != "Call" {
		t.Fatal("rename failed", err)
	}
}

func TestStartSwitchesTasksAtCurrentTime(t *testing.T) {
	for _, cmd := range []string{"start", "start-contiguous"} {
		t.Run(cmd, func(t *testing.T) {
			now := time.Date(2026, 11, 26, 12, 0, 15, 0, time.UTC)
			day := now.Format(dateLayout)
			estimate := 30.0
			previousEnd := now.Add(-30 * time.Minute)
			current := &task{
				ID: "work", Day: day, State: "running", Title: "Code", Minutes: &estimate, Project: "abc",
				Notes: []note{{Text: "history"}}, Sessions: []session{
					{Start: previousEnd.Add(-5 * time.Minute), End: &previousEnd},
					{Start: now.Add(-12 * time.Minute)},
				},
			}
			next := &task{ID: "next", Day: day, State: "pending"}
			s := state{Tasks: []*task{current, next}}
			for _, invalid := range []string{"missing", current.ID} {
				if err := s.apply(day, cmd, []string{invalid}, now, nil); err == nil {
					t.Fatalf("start accepted invalid target %q", invalid)
				}
				if len(s.Tasks) != 2 || current.State != "running" || current.Sessions[1].End != nil {
					t.Fatal("invalid start changed the running task")
				}
			}
			if err := s.apply(day, cmd, []string{next.ID}, now, nil); err != nil {
				t.Fatal(err)
			}
			if len(s.Tasks) != 3 || current.State != "done" || current.Sessions[1].End == nil ||
				!current.Sessions[1].End.Equal(now) || len(current.Notes) != 1 || *current.Minutes != 30 {
				t.Fatalf("invalid original task after switch: %+v", current)
			}
			rest := firstPending(s.rows(day))
			if rest == nil || rest.ID == current.ID || rest.Title != current.Title || rest.Project != current.Project ||
				rest.Minutes == nil || *rest.Minutes != 13 || len(rest.Sessions)+len(rest.Notes) != 0 {
				t.Fatalf("invalid remainder after switch: %+v", rest)
			}
			if s.running() != next || len(next.Sessions) != 1 || !next.Sessions[0].Start.Equal(now) {
				t.Fatalf("invalid new running task: %+v", next)
			}
		})
	}
}

func TestAddAndInterruptUseCurrentSection(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	day := now.Format(dateLayout)
	sections := []section{{ID: "am", Start: "09:00", End: "12:00"}, {ID: "pm", Start: "12:00", End: "16:00"}}
	s := state{}
	for _, tc := range []struct {
		day  string
		at   time.Time
		want string
	}{
		{day, now, "pm"}, {"2026-11-23", now, ""}, {day, now.Add(5 * time.Hour), ""},
	} {
		if err := s.apply(tc.day, "add", []string{"Task"}, tc.at, sections); err != nil {
			t.Fatal(err)
		}
		if got := s.Tasks[len(s.Tasks)-1].SectionID; got != tc.want {
			t.Fatalf("add: got %q want %q", got, tc.want)
		}
	}
	source := &task{ID: "work", Day: day, SectionID: "am", State: "running", Sessions: []session{{Start: now.Add(-time.Hour)}}}
	s.Tasks = append(s.Tasks, source)
	if err := s.apply(day, "interrupt", nil, now, sections); err != nil {
		t.Fatal(err)
	}
	if source.SectionID != "am" || s.running().SectionID != "pm" || firstPending(s.rows(day)).SectionID != "pm" || s.Tasks[0].SectionID != "pm" {
		t.Fatal("incorrect placement across section boundary")
	}
}

func TestCutPasteAcrossDays(t *testing.T) {
	now := time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC)
	const mon, tue = "2026-11-23", "2026-11-24"
	r := routine{ID: "repeat", Title: "Read", FirstDay: mon, Days: []string{"mon", "tue"}}
	s := state{Routines: map[string]routine{r.ID: r}, Order: []string{r.ID}}
	s.fill(mon)
	original := s.rows(mon)[0]
	extra := &task{ID: "extra", Day: mon, State: "pending"}
	s.Tasks = append(s.Tasks, extra)
	run := func(day, cmd string, args ...string) {
		t.Helper()
		if err := s.apply(day, cmd, args, now, nil); err != nil {
			t.Fatal(err)
		}
	}
	run(mon, "cut", extra.ID, original.ID)
	s.fill(tue)
	anchor := s.rows(tue)[0]
	run(tue, "paste", "after", anchor.ID)
	s.fill(mon)
	s.fill(tue)
	if len(s.rows(mon)) != 0 || !slices.Equal(s.rows(tue), []*task{anchor, extra, original}) || original.RoutineID != r.ID {
		t.Fatal("incorrect order or regenerated routine")
	}
	if err := s.apply(tue, "paste", nil, now, nil); err == nil {
		t.Fatal("pasted twice")
	}
	original.State = "done"
	run(tue, "cut", extra.ID, original.ID)
	if err := s.apply(mon, "paste", nil, now, nil); err == nil || !extra.Deleted {
		t.Fatal("partial paste of a log")
	}
	run(tue, "undo-delete")
	if original.Deleted || extra.Deleted {
		t.Fatal("failed to restore cut")
	}
}

func TestSetEndOnPreviousDay(t *testing.T) {
	now := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	start := time.Date(2026, 11, 28, 20, 0, 0, 0, time.UTC)
	for _, args := range [][]string{{"2026-11-28 2030"}, {"2026-11-28", "2030"}} {
		task := &task{ID: "night", Day: "2026-11-28", State: "running", Sessions: []session{{Start: start}}}
		s := state{}
		if err := s.setEnd(task, []string{"2026-11-28 1930"}, now); err == nil || task.State != "running" || task.Sessions[0].End != nil {
			t.Fatal("an end before the start must leave the running interval intact")
		}
		if err := s.setEnd(task, args, now); err != nil {
			t.Fatal(err)
		}
		if end := task.Sessions[0].End; end == nil || !end.Equal(start.Add(30*time.Minute)) || task.State != "done" {
			t.Fatalf("expected the previous day's 20:30 and done, got %v and %s", end, task.State)
		}
	}
}

func TestSetStartWithExplicitDate(t *testing.T) {
	now := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	end := now.Add(-time.Hour)
	want := time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC)
	for _, args := range [][]string{{"2026-12-01", "2300"}, {"2026-12-01 2300"}} {
		item := &task{Day: "2026-12-02", State: "done", Sessions: []session{{Start: now.Add(-2 * time.Hour), End: &end}}}
		s := state{}
		if err := s.setStart(item, args, now); err != nil || !item.Sessions[0].Start.Equal(want) {
			t.Fatalf("expected start on the previous date, got %v, %v", item.Sessions[0].Start, err)
		}
		for _, clock := range []string{"0730", "0830"} {
			if err := s.setStart(item, []string{"2026-12-02", clock}, now); err == nil || !item.Sessions[0].Start.Equal(want) {
				t.Fatalf("invalid start %s must leave the original interval intact", clock)
			}
		}
	}
}

func TestCommandNameSuggestions(t *testing.T) {
	m := terminal{data: &state{Tasks: []*task{{Title: "Review", Project: "Example"}}}}
	m.openCommand("set-")
	matches := m.inputSuggestions()
	if len(matches) != 2 || matches[0].input != "set-start " || matches[1].input != "set-end " {
		t.Fatalf("unexpected command suggestions: %+v", matches)
	}
	m.edit(tea.KeyPressMsg{Code: tea.KeyDown})
	m.edit(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.input != "set-end " || m.inputCursor != len(m.input) {
		t.Fatalf("unexpected completion %q at %d", m.input, m.inputCursor)
	}

	m.openCommand("pro")
	m.edit(tea.KeyPressMsg{Code: tea.KeyTab})
	matches = m.inputSuggestions()
	if m.input != "project " || len(matches) == 0 || matches[0].input != "project @ Example" {
		t.Fatalf("expected project argument suggestions after completion, got %q and %+v", m.input, matches)
	}
}
