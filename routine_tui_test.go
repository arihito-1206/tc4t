package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestRoutineSectionsMoveAndKeepSelection(t *testing.T) {
	now := time.Now()
	repo := repository{path: filepath.Join(t.TempDir(), "tasks.json")}
	s := &state{
		Schema: 1,
		Tasks:  []*task{},
		Order:  []string{"z", "c", "a", "b", "d"},
		Routines: map[string]routine{
			"z": {ID: "z", Title: "Unassigned routine"},
			"c": {ID: "c", Title: "Afternoon routine", SectionID: "afternoon"},
			"a": {ID: "a", Title: "First morning routine", SectionID: "morning"},
			"b": {ID: "b", Title: "Second morning routine", SectionID: "morning"},
			"d": {ID: "d", Title: "Stale assignment", SectionID: "removed"},
		},
	}
	if err := repo.save(s); err != nil {
		t.Fatal(err)
	}
	app := application{store: repo, sections: []section{
		{ID: "morning", Name: "Morning", Start: "09:00", End: "12:00"},
		{ID: "lunch", Name: "Lunch", Start: "12:00", End: "13:00"},
		{ID: "afternoon", Name: "Afternoon", Start: "13:00", End: "18:00"},
	}}
	m := terminal{app: app, data: s, now: now, day: now.Format(dateLayout)}
	m = sectionPress(m, 'v')
	if list := m.routineList(); !slices.Equal(list.rows, []string{"a", "b", "c", "z", "d"}) ||
		len(list.groups) != 4 || list.groups[1].start != list.groups[1].end {
		t.Fatalf("incorrect routine groups: %+v", list)
	}
	if view := m.render(100); !strings.Contains(view, "Morning  09:00 – 12:00") ||
		!strings.Contains(view, "Lunch  12:00 – 13:00") || !strings.Contains(view, "> First morning routine") {
		t.Fatalf("routine view omitted section headings or the selected row:\n%s", view)
	}
	assertSelection := func(id, section string, order ...string) {
		t.Helper()
		list := m.routineList()
		if m.routineTarget(list) != id || m.data.Routines[id].SectionID != section ||
			!slices.Equal(list.rows, order) {
			t.Fatalf("selected %q in %q with order %v, want %q in %q with %v",
				m.routineTarget(list), m.data.Routines[id].SectionID, list.rows, id, section, order)
		}
	}
	m = sectionPress(m, 'J')
	assertSelection("a", "morning", "b", "a", "c", "z", "d")
	m = sectionPress(m, 'J')
	assertSelection("a", "lunch", "b", "a", "c", "z", "d")
	m = sectionPress(m, 'J')
	assertSelection("a", "afternoon", "b", "a", "c", "z", "d")
	m = sectionPress(m, 'K', 'K')
	assertSelection("a", "morning", "b", "a", "c", "z", "d")
	m = sectionPress(m, 'b', 'g', tea.KeyEnter)
	list := m.routineList()
	if m.mode != "routines" || m.routineTarget(list) != "a" || m.data.Routines["a"].SectionID != "" ||
		list.groups[3].start > m.routineIndex {
		t.Fatalf("picker did not move selection into Unassigned: %+v", list)
	}
}

func TestRoutineViewportPagesThroughEmptyGroups(t *testing.T) {
	m := terminal{
		data: &state{}, height: 14,
		app: application{sections: []section{
			{ID: "first", Name: "First", Start: "06:00", End: "07:00"},
			{ID: "second", Name: "Second", Start: "07:00", End: "08:00"},
		}},
	}
	m = sectionPress(m, 'v')
	for range m.routineList().lineCount() {
		m = sectionPress(m, tea.KeyPgDown)
	}
	if view := m.render(80); !strings.Contains(view, "Unassigned") || strings.Contains(view, "First  06:00 – 07:00") {
		t.Fatalf("could not page to empty Unassigned heading:\n%s", view)
	}
}

func TestRoutineSearchAndEditing(t *testing.T) {
	now := time.Now()
	day := now.Format(dateLayout)
	repo := repository{path: filepath.Join(t.TempDir(), "tasks.json")}
	data := &state{Schema: 1, Tasks: []*task{
		{ID: "task", Day: day, Title: "Personal task", State: "pending", SectionID: "morning"},
	}, Order: []string{"read", "hidden", "cards", "dinner"}, Routines: map[string]routine{
		"read":   {ID: "read", Title: "Read English", SectionID: "morning"},
		"hidden": {ID: "hidden", Title: "Breakfast", SectionID: "morning"},
		"cards":  {ID: "cards", Title: "Flashcards", Project: "320.English", SectionID: "morning"},
		"dinner": {ID: "dinner", Title: "Dinner", SectionID: "evening"},
	}}
	if err := repo.save(data); err != nil {
		t.Fatal(err)
	}
	m := terminal{data: data, day: day, now: now, width: 100, height: 18,
		list: true, sectionID: "morning", filter: "Personal", app: application{store: repo, sections: []section{
			{ID: "morning", Name: "Morning", Start: "06:00", End: "12:00"},
			{ID: "evening", Name: "Evening", Start: "18:00", End: "24:00"},
		}},
	}
	m = sectionPress(m, 'v', '/')
	next, _ := m.Update(tea.PasteMsg{Content: "eNGLISH"})
	m = next.(terminal)
	list := m.routineList()
	if view := m.View(); view.Cursor == nil || !strings.Contains(view.Content, "2 matches") ||
		!slices.Equal(list.rows, []string{"read", "cards"}) || len(list.groups) != 1 {
		t.Fatalf("expected live title and project matches in one section: %+v", list)
	}
	m = sectionPress(m, tea.KeyEnter, '/', 'x')
	if view := m.render(100); !strings.Contains(view, "No matching routines.") {
		t.Fatalf("missing empty search state:\n%s", view)
	}
	m = sectionPress(m, tea.KeyEsc, 'j', 'K')
	if m.mode != modeRoutines || m.routineFilter != "eNGLISH" || m.routineTarget(m.routineList()) != "cards" ||
		!slices.Equal(m.data.Order, []string{"read", "cards", "hidden", "dinner"}) {
		t.Fatalf("move must use the hidden neighbor and retain selection: %v, %s", m.data.Order, m.notice)
	}
	m = typeText(sectionPress(m, ':'), "routine-project @ -")
	m = sectionPress(m, tea.KeyEnter)
	if m.mode != modeRoutines || m.data.Routines["cards"].Project != "" ||
		m.routineTarget(m.routineList()) != "read" {
		t.Fatalf("filtered edit targeted the wrong row or left a stale selection: %s", m.notice)
	}
	m = sectionPress(m, tea.KeyEsc)
	if m.mode != modeRoutines || m.routineFilter != "" || len(m.routineList().rows) != 4 {
		t.Fatal("clearing the filter should keep the routine list open")
	}
	m = sectionPress(m, tea.KeyEsc)
	if m.mode != "" || m.filter != "Personal" || len(m.visibleRows()) != 1 {
		t.Fatal("routine search changed the task filter")
	}
}

func TestRoutineProjectEditingReturnsToRoutineList(t *testing.T) {
	now := time.Now()
	day := now.Format(dateLayout)
	repo := repository{path: filepath.Join(t.TempDir(), "tasks.json")}
	s := &state{Schema: 1, Tasks: []*task{{ID: "past-task", Day: day, State: "done", Project: "Shared Office"}},
		Order: []string{"r1"}, Routines: map[string]routine{
			"r1": {ID: "r1", Title: "Read", Project: "PJ-04", FirstDay: day},
		}}
	if err := repo.save(s); err != nil {
		t.Fatal(err)
	}
	m := terminal{app: application{store: repo}, data: s, day: day, now: now}
	m = sectionPress(m, 'v', 'P')
	if view := m.render(100); m.input != "routine-project r1 " || !strings.Contains(view, "PJ-04 · Current") ||
		!strings.Contains(view, "Shared Office") || !strings.Contains(view, "Clear project") {
		t.Fatalf("missing initial project choices:\n%s", view)
	}
	m = typeText(m, "office")
	m = sectionPress(m, tea.KeyDown, tea.KeyEnter)
	if m.mode != "routines" || m.data.Routines["r1"].Project != "Shared Office" {
		t.Fatalf("edit did not save and return to routines: %q", m.mode)
	}
	m = sectionPress(m, 'P', tea.KeyEsc)
	if m.mode != "routines" || m.data.Routines["r1"].Project != "Shared Office" {
		t.Fatal("cancel did not return to routines")
	}
	for _, command := range []string{"routine-project", "routine-code"} {
		m = sectionPress(m, tea.KeyEsc, ':')
		want := command + " @  Hub"
		m = typeText(m, command+" r1 "+want)
		m = sectionPress(m, tea.KeyEnter)
		if m.mode != "" || m.data.Routines["r1"].Project != want {
			t.Fatalf("%s did not preserve project spaces or @: %q", command, m.notice)
		}
		m = sectionPress(m, 'v')
	}
	m = sectionPress(m, 'P', '-', tea.KeyEnter)
	if m.mode != "routines" || m.data.Routines["r1"].Project != "" {
		t.Fatal("typing - did not clear the routine project")
	}
}

func TestRoutineRepeatCanBeSetFromTaskList(t *testing.T) {
	now := time.Date(2026, 11, 20, 9, 0, 0, 0, time.Local)
	day := now.Format(dateLayout)
	repo := repository{filepath.Join(t.TempDir(), "tasks.json")}
	s := &state{Schema: 1, Tasks: []*task{
		{ID: "task", Day: day, Title: "Read", State: "done", Sessions: []session{{Start: now.Add(-20 * time.Minute), End: &now}}},
	}}
	if err := repo.save(s); err != nil {
		t.Fatal(err)
	}
	m := terminal{app: application{store: repo}, data: s, day: day, now: now, list: true}
	m = sectionPress(m, 'R')
	if view := m.render(100); !strings.Contains(view, "@ Read") || !strings.Contains(view, "Actual 00:20:00") {
		t.Fatalf("command view omitted the selected task or actual time:\n%s", view)
	}
	if view := m.render(100); !strings.Contains(view, "Every day · daily") ||
		!strings.Contains(view, "2nd Tuesday of each month · monthly:2:tue") {
		t.Fatalf("command view omitted frequency choices:\n%s", view)
	}
	m = sectionPress(m, tea.KeyTab)
	if m.input != "routine @ daily " {
		t.Fatalf("Tab did not insert the daily frequency: %q", m.input)
	}
	m = sectionPress(m, tea.KeyEsc, 'R')
	m = typeText(m, "monthly:")
	if view := m.render(100); !strings.Contains(view, "1st of each month · monthly:1") ||
		!strings.Contains(view, "2nd Tuesday of each month · monthly:2:tue") || strings.Contains(view, "Every day · daily") {
		t.Fatalf("frequency choices did not match the typed prefix:\n%s", view)
	}
	m = sectionPress(m, tea.KeyEsc, 'R')
	m = typeText(m, "daily/")
	if view := m.render(100); !strings.Contains(view, "Every 2 days · daily/2") {
		t.Fatalf("missing example for the daily interval:\n%s", view)
	}
	m = sectionPress(m, tea.KeyEsc, 'R')
	m = typeText(m, "weekly:1:tue 30 from 2026-12-15")
	if view := m.render(100); !strings.Contains(view, "Preview: Every Tuesday · From 2026-12-15 · Estimate 30m") {
		t.Fatalf("command view omitted the draft preview:\n%s", view)
	}
	m = sectionPress(m, tea.KeyEnter, 'R')
	if view := m.render(100); !strings.Contains(view, "Routine starts 2026-12-15") ||
		!strings.Contains(view, "Every Tuesday · tue · Current") {
		t.Fatalf("command view omitted the saved frequency or start date:\n%s", view)
	}
	m = sectionPress(m, tea.KeyEsc, 'v')
	view := m.render(100)
	if !strings.Contains(view, "tue") || !strings.Contains(view, "00:30") {
		t.Fatalf("routine view omitted the repeat rule or estimate:\n%s", view)
	}
}

func TestRoutineDeleteStopsGenerationAndKeepsSavedWork(t *testing.T) {
	now := time.Now()
	day := now.Format(dateLayout)
	repo := repository{filepath.Join(t.TempDir(), "tasks.json")}
	end := now.Add(-time.Minute)
	s := &state{Schema: 1, Order: []string{"removed", "kept"}, Routines: map[string]routine{
		"removed": {ID: "removed", Title: "Archive", Repeat: "daily/2", FirstDay: day},
		"kept":    {ID: "kept", Title: "Keep", Days: repeatWeek, FirstDay: day},
	}, Tasks: []*task{
		{ID: "history", Day: day, Title: "Archive", State: "done", RoutineID: "removed",
			Sessions: []session{{Start: end.Add(-time.Minute), End: &end}}},
	}}
	if err := repo.save(s); err != nil {
		t.Fatal(err)
	}
	app := application{store: repo}
	m := terminal{app: app, data: s, day: day, now: now}
	m = sectionPress(m, 'v', 'd', tea.KeyEsc)
	if m.mode != "routines" || len(m.data.Routines) != 2 {
		t.Fatal("cancel changed the routine list")
	}
	m = sectionPress(m, 'd', 'd')
	if _, exists := m.data.Routines["removed"]; exists || !slices.Equal(m.data.Order, []string{"kept"}) {
		t.Fatalf("routine was not removed: %v", m.data.Order)
	}
	saved, err := repo.load(t.Context())
	if err != nil || len(saved.Tasks) != 1 || saved.Tasks[0].ID != "history" || len(saved.Tasks[0].Sessions) != 1 {
		t.Fatalf("deletion changed the saved work: %v", err)
	}
	later := now.AddDate(0, 0, 2).Format(dateLayout)
	future, err := app.execute(t.Context(), later, "ls", nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if rows := future.rows(later); len(rows) != 1 || rows[0].RoutineID != "kept" {
		t.Fatalf("unexpected routines generated after deletion: %v", rows)
	}
}
