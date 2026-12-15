package main

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestRoutineClipboardKeys(t *testing.T) {
	day := "2026-12-15"
	order := []string{"a", "hidden", "b", "c"}
	data := &state{
		Schema: recipeSchema,
		Order:  slices.Clone(order),
		Routines: map[string]routine{
			"a":      {ID: "a", Title: "match A", SectionID: "morning", Recipe: []recipeStep{{Text: "check"}}},
			"hidden": {ID: "hidden", Title: "other", SectionID: "morning"},
			"b":      {ID: "b", Title: "match B", SectionID: "evening"},
			"c":      {ID: "c", Title: "match C", SectionID: "evening"},
		},
		Tasks: []*task{{ID: "done", Day: day, State: "done", RoutineID: "a"}},
	}
	repo := repository{path: filepath.Join(t.TempDir(), "tasks.json")}
	if err := repo.save(data); err != nil {
		t.Fatal(err)
	}
	m := terminal{day: day, data: data, mode: modeRoutines, routineFilter: "match", height: 40,
		app: application{store: repo, sections: []section{{ID: "morning"}, {ID: "evening"}}}}
	m = sectionPress(m, 'd', tea.KeyEsc, '3', 'd', 'd')
	if !slices.Equal(m.data.Order, []string{"hidden"}) || len(m.data.Tasks) != 1 {
		t.Fatalf("filtered cut: order %v, tasks %d, notice %q", m.data.Order, len(m.data.Tasks), m.notice)
	}
	m = sectionPress(m, 'p')
	if len(m.data.Order) != 1 {
		t.Fatal("paste unexpectedly succeeded with an empty filtered list")
	}
	m = sectionPress(m, 'U')
	if !slices.Equal(m.data.Order, order) || m.data.Tasks[0].RoutineID != "a" {
		t.Fatalf("undo: order %v, notice %q", m.data.Order, m.notice)
	}

	m = sectionPress(m, '3', 'y', 'y', 'p', 'p')
	seen := make(map[string]bool)
	for _, id := range m.data.Order {
		if seen[id] {
			t.Fatalf("duplicate ID after repeated paste: %s", id)
		}
		seen[id] = true
		if !slices.Contains(order, id) && m.data.Routines[id].SectionID != "morning" {
			t.Fatalf("copy used the wrong destination section: %+v", m.data.Routines[id])
		}
	}
	if len(seen) != 10 || len(m.data.Tasks) != 1 {
		t.Fatalf("copy should add six routines and leave existing tasks intact, got %d routines and %d tasks", len(seen), len(m.data.Tasks))
	}
	m = sectionPress(m, 'g', 'd', 'd', 'G', 'p')
	if r := m.data.Routines["a"]; r.ID != "a" || r.SectionID != "evening" {
		t.Fatalf("cut should move the same ID into the destination section: %+v", r)
	}
	if m.data.Tasks[0].RoutineID != "a" || len(m.data.Order) != 10 {
		t.Fatal("moving the routine changed its task association or the routine count")
	}
}

func TestRoutineCutFailureAndRestoreConflict(t *testing.T) {
	repo := repository{path: filepath.Join(t.TempDir(), "tasks.json")}
	app := application{store: repo}
	data := &state{Schema: currentSchema, Tasks: []*task{}, Order: []string{"a", "b"},
		Routines: map[string]routine{"a": {ID: "a", Title: "A"}, "b": {ID: "b", Title: "B"}}}
	if err := repo.save(data); err != nil {
		t.Fatal(err)
	}
	m := terminal{app: app, data: data, mode: modeRoutines, day: "2026-12-15"}
	stored, err := repo.update(context.Background(), func(s *state) error {
		r := s.Routines["b"]
		r.Title = "Changed elsewhere"
		s.Routines["b"] = r
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m = sectionPress(m, '2', 'd', 'd')
	if len(m.routineClipboard.cuts) != 0 {
		t.Fatal("failed cut created undo history")
	}
	current, err := repo.load(context.Background())
	if err != nil || !slices.Equal(current.Order, data.Order) {
		t.Fatalf("failed cut modified storage: %v, %v", current, err)
	}
	m.data = stored
	m = sectionPress(m, '2', 'd', 'd')
	m = sectionPress(m, 'p', 'U')
	if !slices.Equal(m.data.Order, data.Order) || len(m.routineClipboard.cuts) != 0 {
		t.Fatalf("pasting a cut should restore original IDs and consume it: %v, %q", m.data.Order, m.notice)
	}

	m = sectionPress(m, '2', 'd', 'd')
	if _, err := repo.update(context.Background(), func(s *state) error {
		s.Routines["b"] = routine{ID: "b", Title: "Conflicting routine"}
		s.Order = append(s.Order, "b")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	m = sectionPress(m, 'U')
	current, err = repo.load(context.Background())
	if err != nil || !slices.Equal(current.Order, []string{"b"}) || len(m.routineClipboard.cuts) != 1 {
		t.Fatalf("restore conflict changed storage or consumed undo: %v, %q, %v", current, m.notice, err)
	}
}

func TestListOperator(t *testing.T) {
	var o listOperator
	for _, key := range []string{"1", "5", "y"} {
		if result := o.handle(key, "a", 10, true, "cut", ""); !result.consumed || result.key != "" {
			t.Fatalf("prefix %q: %+v", key, result)
		}
	}
	if result := o.handle("y", "a", 10, true, "cut", ""); result.key != "y" || result.count != 10 {
		t.Fatalf("count must be capped: %+v", result)
	}
	for _, next := range []string{"esc", "j", "d"} {
		o.handle("d", "a", 0, false, "delete", "")
		result := o.handle(next, "different", 0, false, "delete", "")
		if result.key != "" || result.consumed != (next != "j") || o != (listOperator{}) {
			t.Fatalf("interrupted by %q: %+v, state %+v", next, result, o)
		}
	}
}

func TestRoutineUndoUsesReverseCutOrder(t *testing.T) {
	day := "2026-12-15"
	repo := repository{path: filepath.Join(t.TempDir(), "tasks.json")}
	data := &state{
		Schema: currentSchema,
		Order:  []string{"a", "b", "c"},
		Routines: map[string]routine{
			"a": {ID: "a", Title: "A"},
			"b": {ID: "b", Title: "B"},
			"c": {ID: "c", Title: "C"},
		},
		Tasks: []*task{},
	}
	if err := repo.save(data); err != nil {
		t.Fatal(err)
	}
	m := terminal{day: day, data: data, app: application{store: repo}, mode: modeRoutines}
	m = sectionPress(m, 'd', 'd', 'd', 'd', 'U')
	if !slices.Equal(m.data.Order, []string{"b", "c"}) {
		t.Fatalf("first undo restored wrong routines: %v", m.data.Order)
	}
	m = sectionPress(m, 'p')
	if !slices.Equal(m.data.Order, []string{"b", "c"}) {
		t.Fatal("an older cut became pasteable")
	}

	reloaded, err := repo.load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	restarted := terminal{day: day, data: reloaded, app: m.app, mode: modeRoutines}
	restarted = sectionPress(restarted, 'U')
	if !slices.Equal(restarted.data.Order, []string{"b", "c"}) {
		t.Fatal("undo history survived restart")
	}

	m = sectionPress(m, 'U')
	if !slices.Equal(m.data.Order, []string{"a", "b", "c"}) {
		t.Fatalf("second undo did not restore the original order: %v", m.data.Order)
	}
}
