package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
)

type routineClipboard struct {
	copies    []routine
	cuts      []routineCut
	pasteable bool
}

type routineCut struct {
	routines []routine
	order    []string
}

func snapshotRoutine(r routine) routine {
	r.Days = slices.Clone(r.Days)
	r.Recipe = slices.Clone(r.Recipe)
	if r.Minutes != nil {
		minutes := *r.Minutes
		r.Minutes = &minutes
	}
	return r
}

func (a application) cutRoutines(expected []routine) (*state, routineCut, error) {
	var cut routineCut
	s, err := a.store.update(context.Background(), func(s *state) error {
		cut = routineCut{order: slices.Clone(s.Order)}
		ids := make([]string, 0, len(expected))
		for _, snapshot := range expected {
			r, ok := s.Routines[snapshot.ID]
			if !ok || !slices.Contains(s.Order, r.ID) || !reflect.DeepEqual(r, snapshot) {
				return errors.New("selected routines changed elsewhere; reopen the list before cutting")
			}
			cut.routines = append(cut.routines, snapshotRoutine(r))
			ids = append(ids, r.ID)
		}
		return s.deleteRoutines(ids)
	})
	return s, cut, err
}

func (a application) pasteRoutines(copies []routine, anchor string, moving bool) (*state, string, error) {
	var first string
	s, err := a.store.update(context.Background(), func(s *state) error {
		at := len(s.Order)
		section := ""
		if anchor != "" {
			r, ok := s.Routines[anchor]
			index := slices.Index(s.Order, anchor)
			if !ok || index < 0 {
				return errors.New("paste destination no longer exists")
			}
			at = index + 1
			if _, valid := sectionByID(a.sections, r.SectionID); valid || len(a.sections) == 0 {
				section = r.SectionID
			}
		}
		ids := make([]string, 0, len(copies))
		for _, snapshot := range copies {
			r := snapshotRoutine(snapshot)
			if !moving {
				r.ID = identifier()
				r.Recipe = freshRecipe(r.Recipe)
			}
			if _, exists := s.Routines[r.ID]; exists {
				return errors.New("routine ID already exists")
			}
			if anchor != "" {
				r.SectionID = section
			}
			s.Routines[r.ID] = r
			ids = append(ids, r.ID)
		}
		s.Order = slices.Insert(s.Order, at, ids...)
		first = ids[0]
		return nil
	})
	return s, first, err
}

func (a application) restoreRoutineCut(cut routineCut) (*state, error) {
	return a.store.update(context.Background(), func(s *state) error {
		restoring := make(map[string]routine, len(cut.routines))
		for _, r := range cut.routines {
			if _, exists := s.Routines[r.ID]; exists {
				return errors.New("routine ID already exists")
			}
			restoring[r.ID] = r
		}
		for index, id := range cut.order {
			r, ok := restoring[id]
			if !ok {
				continue
			}
			at := len(s.Order)
			foundNext := false
			for _, next := range cut.order[index+1:] {
				if pos := slices.Index(s.Order, next); pos >= 0 {
					at, foundNext = pos, true
					break
				}
			}
			if !foundNext {
				for previous := index - 1; previous >= 0; previous-- {
					if pos := slices.Index(s.Order, cut.order[previous]); pos >= 0 {
						at = pos + 1
						break
					}
				}
			}
			s.Routines[id] = snapshotRoutine(r)
			s.Order = slices.Insert(s.Order, at, id)
		}
		return nil
	})
}

func (m *terminal) applyRoutineOperator(key string, ids []string) {
	routines := make([]routine, 0, len(ids))
	for _, id := range ids {
		routines = append(routines, snapshotRoutine(m.data.Routines[id]))
	}
	clipboard := &m.routineClipboard
	if key == "y" {
		clipboard.copies = routines
		clipboard.pasteable = false
		m.notice = fmt.Sprintf("Copied %d routine(s). p paste.", len(ids))
		return
	}
	s, cut, err := m.app.cutRoutines(routines)
	if err != nil {
		m.notice = err.Error()
		return
	}
	clipboard.copies = nil
	clipboard.pasteable = true
	clipboard.cuts = append(slices.Clip(clipboard.cuts), cut)
	s.fill(m.day)
	m.data = s
	m.scrollRoutines()
	m.notice = fmt.Sprintf("Cut %d routine(s). p paste · U restore.", len(ids))
}

func (m *terminal) pasteRoutines(anchor string) {
	if anchor == "" && (m.routineFilter != "" || len(m.routineList().rows) > 0) {
		m.notice = "Select a routine to paste after, or clear the filter."
		return
	}
	clipboard := &m.routineClipboard
	copies := clipboard.copies
	last := len(clipboard.cuts) - 1
	moving := clipboard.pasteable
	if moving {
		copies = clipboard.cuts[last].routines
	}
	if len(copies) == 0 {
		m.notice = "No routines to paste."
		return
	}
	s, first, err := m.app.pasteRoutines(copies, anchor, moving)
	if err != nil {
		m.notice = err.Error()
		return
	}
	if moving {
		clipboard.cuts = clipboard.cuts[:last]
		clipboard.pasteable = false
	}
	m.selectChangedRoutine(s, first)
	m.notice = fmt.Sprintf("Pasted %d routine(s).", len(copies))
}

func (m *terminal) undoRoutineCut() {
	clipboard := &m.routineClipboard
	last := len(clipboard.cuts) - 1
	if last < 0 {
		m.notice = "No routine cut to restore in this session."
		return
	}
	cut := clipboard.cuts[last]
	s, err := m.app.restoreRoutineCut(cut)
	if err != nil {
		m.notice = err.Error()
		return
	}
	clipboard.cuts = clipboard.cuts[:last]
	clipboard.pasteable = false
	m.selectChangedRoutine(s, cut.routines[0].ID)
	m.notice = fmt.Sprintf("Restored %d routine(s).", len(cut.routines))
}

func (m *terminal) selectChangedRoutine(s *state, id string) {
	s.fill(m.day)
	m.data = s
	if !slices.Contains(m.routineList().rows, id) {
		m.routineFilter = ""
	}
	m.selectRoutine(id)
}
