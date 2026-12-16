package main

import (
	"cmp"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func fitTestNow() time.Time {
	return time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
}

func fitTestTask(id, at string, estimate int) *task {
	t := &task{ID: id, Title: id, Day: fitTestNow().Format(dateLayout), State: "pending", ScheduledStart: at}
	if estimate >= 0 {
		t.Minutes = new(float64(estimate))
	}
	return t
}

func fitTestIDs(tasks []*task) []string {
	ids := make([]string, 0, len(tasks))
	for _, task := range tasks {
		ids = append(ids, task.ID)
	}
	return ids
}

func TestFitGreedyOrder(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tasks []*task
		want  string
	}{
		{"empty", nil, ""},
		{"no fixed", []*task{fitTestTask("long", "", 90), fitTestTask("short", "", 10)}, "long short"},
		{"exact fit", []*task{fitTestTask("long", "", 60), fitTestTask("meeting", "09:45", 15), fitTestTask("exact", "", 45)}, "exact meeting long"},
		{"already fit", []*task{fitTestTask("exact", "", 45), fitTestTask("meeting", "09:45", 15), fitTestTask("long", "", 60)}, "exact meeting long"},
		{"nothing fits", []*task{fitTestTask("long", "", 90), fitTestTask("meeting", "09:30", 15), fitTestTask("second", "", 45)}, "meeting long second"},
		{"use first that fits", []*task{fitTestTask("long", "", 60), fitTestTask("first", "", 20), fitTestTask("meeting", "09:30", 15),
			fitTestTask("shortest", "", 15), fitTestTask("exact-tail", "", 10)}, "first exact-tail meeting long shortest"},
		{"multiple fixed", []*task{fitTestTask("setup", "", 5), fitTestTask("design", "", 60), fitTestTask("scrum", "10:00", 15),
			fitTestTask("review", "", 30), fitTestTask("reply", "", 15), fitTestTask("1on1", "11:00", 30), fitTestTask("slack", "", 10)},
			"setup review reply slack scrum 1on1 design"},
		{"unknown boundary", []*task{fitTestTask("long", "", 60), fitTestTask("early", "09:30", 10), fitTestTask("unknown", "", -1),
			fitTestTask("late", "10:00", 10), fitTestTask("short", "", 10)}, "early long unknown late short"},
		{"stable fixed ties", []*task{fitTestTask("later", "09:45", 10), fitTestTask("first", "09:15", 0), fitTestTask("second", "09:15", 0)},
			"first second later"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := fitTestNow()
			s := &state{Tasks: slices.Clone(tc.tasks)}
			result := fitPlan(s, now.Format(dateLayout), nil, now)
			if _, err := applyFitOrder(s, now.Format(dateLayout), nil, now, result.orders, false); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(fitTestIDs(s.Tasks), " "); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if next := fitPlan(s, now.Format(dateLayout), nil, now); next.moved != 0 {
				t.Fatalf("second Auto Fit moved %d rows", next.moved)
			}
		})
	}
}

func TestFitReportsCrossSectionConflictAndPreservesTasks(t *testing.T) {
	now := fitTestNow()
	day := now.Format(dateLayout)
	sections := []section{
		{ID: "am", Name: "Morning", Start: "08:00", End: "10:00"},
		{ID: "pm", Name: "Later", Start: "10:00", End: "12:00"},
	}
	running := fitTestTask("Running", "", 30)
	running.State, running.Sessions = "running", []session{{Start: now.Add(-10 * time.Minute)}}
	long := fitTestTask("Long", "", 60)
	late := fitTestTask("Overrun", "09:50", 35)
	short := fitTestTask("Short", "", 10)
	next := fitTestTask("Next meeting", "10:00", 0)
	unknown := fitTestTask("No estimate", "10:00", -1)
	past := fitTestTask("Missed meeting", "08:59", 0)
	long.SectionID, late.SectionID, past.SectionID = "am", "am", "am"
	short.SectionID, next.SectionID, unknown.SectionID = "pm", "pm", "pm"
	old := fitTestTask("Done", "09:25", 120)
	deleted := fitTestTask("Deleted", "09:22", 120)
	old.State, deleted.Deleted = "done", true
	s := &state{Tasks: []*task{long, next, running, old, late, deleted, past, unknown, short}}
	result := fitPlan(s, day, sections, now)
	report := strings.Join(result.warnings, "\n") + "\n" + strings.Join(result.capacity, "\n")
	for _, text := range []string{"Missed meeting · fixed time already passed", "21m late after Running", "extends past Morning",
		"Next meeting · 85m late", "same start as Next meeting", "duration unknown", "Morning · 85m over"} {
		if !strings.Contains(report, text) {
			t.Errorf("missing %q in %s", text, report)
		}
	}
	if _, err := applyFitOrder(s, day, sections, now, result.orders, false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(fitTestIDs(s.Tasks), " "); got != "Missed meeting Next meeting Running Done Overrun Deleted Long No estimate Short" {
		t.Fatalf("unexpected saved order: %s", got)
	}
}

func TestFitUsesLegacyRemainingEstimateAndUnknownRunningTime(t *testing.T) {
	now := fitTestNow()
	legacy := fitTestTask("Paused", "", 45)
	legacy.Sessions = []session{{Start: now.Add(-35 * time.Minute), End: &now}}
	running := fitTestTask("Running", "", -1)
	running.State = "running"
	running.Sessions = []session{{Start: now.Add(-10 * time.Minute)}}
	late := fitTestTask("Meeting", "09:10", 10)
	s := &state{Tasks: []*task{running, late, legacy}}
	result := fitPlan(s, now.Format(dateLayout), nil, now)
	if len(result.orders) != 1 || strings.Join(result.orders[0].after, " ") != "Paused Meeting" {
		t.Fatalf("remaining 10 minutes did not fit: %+v", result)
	}
	// One more minute of running time makes even this small fit infeasible.
	running.Minutes = new(11.0)
	result = fitPlan(s, now.Format(dateLayout), nil, now)
	if len(result.orders) != 0 {
		t.Fatalf("placed a task in time already taken by running work: %+v", result)
	}
}

func TestFitCommandUndoAndNoOpPreserveFile(t *testing.T) {
	m, repo := reviewTerminal(t, []*task{
		fitTestTask("Long", "", 60), fitTestTask("Meeting", "10:30", 15), fitTestTask("Short", "", 15),
	})
	for _, task := range m.data.Tasks {
		task.SectionID = "morning"
	}
	if err := repo.save(m.data); err != nil {
		t.Fatal(err)
	}
	m.list, m.filter = true, "Long"
	command := func(m terminal, cmd string) terminal {
		return sectionPress(typeText(sectionPress(m, ':'), cmd), tea.KeyEnter)
	}
	m = command(m, "fit")
	if got := strings.Join(fitTestIDs(m.data.Tasks), " "); got != "Short Meeting Long" || m.mode != "" {
		t.Fatalf("fit got %s: %s", got, m.notice)
	}
	m = command(m, "fit-report")
	if m.mode != modeFitReport || !strings.Contains(m.render(30), "Auto Fit") {
		t.Fatalf("report: %s", m.render(30))
	}
	m = sectionPress(m, tea.KeyEsc)
	before, err := os.Stat(repo.path)
	if err != nil {
		t.Fatal(err)
	}
	m = command(m, "fit")
	after, err := os.Stat(repo.path)
	if err != nil || !os.SameFile(before, after) || len(m.fit.undo.orders) == 0 {
		t.Fatalf("no-op rewrote file or replaced undo: %v", err)
	}
	_, err = repo.update(t.Context(), func(s *state) error {
		s.Tasks[0].Notes = []note{{Text: "preserve this"}}
		s.Tasks[0].Title = "Renamed Short"
		other := fitTestTask("New", "", 10)
		other.SectionID = "morning"
		s.Tasks = slices.Insert(s.Tasks, 1, other)
		s.Tasks[2].State = "done"
		s.Tasks[2].Sessions = []session{{Start: m.now.Add(-time.Minute), End: &m.now}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m = command(m, "fit-undo")
	s, err := repo.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(fitTestIDs(s.Tasks), " "); got != "Long New Meeting Short" || m.notice != "Auto Fit undone." {
		t.Fatalf("undo got %s: %s", got, m.notice)
	}
	if s.Tasks[2].State != "done" || len(s.Tasks[2].Sessions) != 1 ||
		s.Tasks[3].Title != "Renamed Short" || !slices.Equal(s.Tasks[3].Notes, []note{{Text: "preserve this"}}) {
		t.Fatal("undo lost subsequent edits or time records")
	}
}

func TestFitNoOpDoesNotMaterializeRoutines(t *testing.T) {
	m, repo := reviewTerminal(t, []*task{})
	_, err := repo.update(t.Context(), func(s *state) error {
		s.Routines["regular"] = routine{ID: "regular", Title: "Routine", Repeat: "daily", FirstDay: m.day}
		s.Order = []string{"regular"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s, result, err := m.app.autoFit(t.Context(), m.day, m.now)
	if err != nil || len(s.Tasks) != 1 || result.moved != 0 {
		t.Fatalf("fit should see the generated task and keep its order: %+v %v", result, err)
	}
	s, err = repo.load(t.Context())
	if err != nil || len(s.Tasks) != 0 {
		t.Fatalf("no-op persisted tasks: %+v %v", s, err)
	}
}

func TestFitCarriesOnlyUnstartedFlexibleTasksFromEndedSections(t *testing.T) {
	long := fitTestTask("Long", "", 60)
	meeting := fitTestTask("Meeting", "13:15", 15)
	short := fitTestTask("Short", "", 10)
	fixed := fitTestTask("Morning meeting", "11:45", 0)
	paused := fitTestTask("Paused", "", 0)
	done := fitTestTask("Done", "", 0)
	deleted := fitTestTask("Deleted", "", 0)
	future := fitTestTask("Later", "", 0)
	unassigned := fitTestTask("Unassigned", "", 0)
	yesterday := fitTestTask("Yesterday", "", 10)
	m, repo := reviewTerminal(t, []*task{long, meeting, short, fixed, paused, done, deleted, future, unassigned, yesterday})
	m.now = time.Date(2026, 11, 20, 13, 0, 0, 0, m.now.Location())
	m.app.sections = []section{
		{ID: "morning", Name: "Morning", Start: "06:00", End: "12:00"},
		{ID: "afternoon", Name: "Afternoon", Start: "13:00", End: "14:00"},
		{ID: "evening", Name: "Evening", Start: "18:00", End: "24:00"},
	}
	for _, item := range []*task{long, fixed, paused, done, deleted, yesterday} {
		item.SectionID = "morning"
	}
	meeting.SectionID, short.SectionID = "afternoon", "afternoon"
	paused.Sessions = []session{{Start: m.now.Add(-2 * time.Hour), End: &m.now}}
	done.State, deleted.Deleted = "done", true
	future.SectionID, yesterday.Day = "evening", "2026-11-19"
	if err := repo.save(m.data); err != nil {
		t.Fatal(err)
	}
	original := slices.Clone(m.data.Tasks)
	s, fit, err := m.app.autoFit(t.Context(), m.day, m.now)
	if err != nil || !slices.Equal(fit.transfers, []fitTransfer{{id: long.ID, from: "morning", to: "afternoon"}}) {
		t.Fatalf("carried the wrong tasks: %+v, %v", fit.transfers, err)
	}
	if got := strings.Join(fitTestIDs(s.Tasks[:3]), " "); got != "Short Meeting Long" ||
		s.Tasks[2].SectionID != "afternoon" || !strings.Contains(strings.Join(fit.capacity, "\n"), "Afternoon · 30m over") {
		t.Fatalf("carry and fit did not place Long after the meeting: %s, %+v", got, fit)
	}
	if !reflect.DeepEqual(s.Tasks[3:], original[3:]) {
		t.Fatal("fit changed an ineligible task")
	}
	_, repeat, err := m.app.autoFit(t.Context(), m.day, m.now)
	if err != nil || len(repeat.transfers) != 0 || repeat.moved != 0 {
		t.Fatalf("repeating Auto Fit changed the plan again: %+v, %v", repeat, err)
	}
	s, changed, err := m.app.undoFit(t.Context(), m.day, m.now, fit.fitChanges)
	if err != nil || !changed || !reflect.DeepEqual(s.Tasks, original) {
		t.Fatalf("undo did not restore the original section and order: %v, %v", changed, err)
	}
}

func TestFitCommandCarriesWithoutAReorderAndSkipsSectionGaps(t *testing.T) {
	item := fitTestTask("Carry", "", 10)
	m, repo := reviewTerminal(t, []*task{item})
	item.SectionID = "morning"
	m.app.sections[1].Start = "13:00"
	m.now = time.Date(2026, 11, 20, 12, 30, 0, 0, m.now.Location())
	if err := repo.save(m.data); err != nil {
		t.Fatal(err)
	}
	command := func(m terminal, cmd string) terminal {
		return sectionPress(typeText(sectionPress(m, ':'), cmd), tea.KeyEnter)
	}
	m = command(m, "fit")
	if m.data.Tasks[0].SectionID != "morning" || len(m.fit.undo.transfers) != 0 {
		t.Fatal("fit moved a task without a current section")
	}
	m.now = m.now.Add(30 * time.Minute)
	m = command(m, "fit")
	if m.data.Tasks[0].SectionID != "afternoon" || len(m.fit.undo.transfers) != 1 || len(m.fit.undo.orders) != 0 ||
		!strings.Contains(m.notice, "1 moved to current section") {
		t.Fatalf("fit did not save a transfer-only change: %s", m.notice)
	}
	_, err := repo.update(t.Context(), func(s *state) error {
		s.Tasks[0].Title = "Updated title"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m = command(m, "fit-undo")
	s, err := repo.load(t.Context())
	if err != nil || s.Tasks[0].SectionID != "morning" || s.Tasks[0].Title != "Updated title" {
		t.Fatalf("undo did not restore a transfer-only change: %s, %v", m.notice, err)
	}
}

func FuzzFitIsIdempotent(f *testing.F) {
	f.Add([]byte{17, 80, 3, 72, 40, 15, 198, 7})
	f.Add([]byte{32, 1, 55, 2, 55, 3, 0, 4})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		now := fitTestNow()
		day := now.Format(dateLayout)
		sections := []section{
			{ID: "am", Name: "AM", Start: "08:00", End: "10:00"},
			{ID: "pm", Name: "PM", Start: "10:00", End: "15:00"},
		}
		s := &state{}
		var original []task
		for i, b := range data[:min(len(data), 48)] {
			at := ""
			if b%4 == 1 {
				at = now.Add(time.Duration(b/4) * 3 * time.Minute).Format("15:04")
			}
			estimate := int(b % 85)
			if b%5 == 0 {
				estimate = -1
			}
			item := fitTestTask(string(rune('a'+i)), at, estimate)
			item.SectionID = sections[int(b/2)%len(sections)].ID
			if b%13 == 1 {
				item.State = "done"
			}
			item.Deleted = b%19 == 1
			s.Tasks = append(s.Tasks, item)
			copied := *item
			if item.Minutes != nil {
				copied.Minutes = new(*item.Minutes)
			}
			original = append(original, copied)
		}
		result := fitPlan(s, day, sections, now)
		if again := fitPlan(s, day, sections, now); !reflect.DeepEqual(result, again) {
			t.Fatal("same input produced different plans")
		}
		for i, item := range s.Tasks {
			if !reflect.DeepEqual(*item, original[i]) {
				t.Fatal("planner modified the input")
			}
		}
		if _, err := applyFitOrder(s, day, sections, now, result.orders, false); err != nil {
			t.Fatal(err)
		}
		first := slices.Clone(s.Tasks)
		again := fitPlan(s, day, sections, now)
		if _, err := applyFitOrder(s, day, sections, now, again.orders, false); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first, s.Tasks) {
			t.Fatal("Auto Fit is not idempotent")
		}
		sorted := slices.Clone(s.Tasks)
		slices.SortFunc(sorted, func(a, b *task) int { return cmp.Compare(a.ID, b.ID) })
		if len(sorted) != len(original) {
			t.Fatal("task count changed")
		}
		for i, item := range sorted {
			if !reflect.DeepEqual(*item, original[i]) {
				t.Fatal("task data changed")
			}
		}
	})
}
