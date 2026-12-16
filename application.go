package main

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Both methods return snapshots owned by the caller. update applies change to
// the current state and commits it atomically with respect to other updates.
// An error from change discards its mutations. Stores may rerun change when
// retrying a transaction, so the callback must have no external side effects.
type stateStore interface {
	load(context.Context) (*state, error)
	update(context.Context, func(*state) error) (*state, error)
	updateIfChanged(context.Context, func(*state) (bool, error)) (*state, error)
}

type application struct {
	store    stateStore
	sections []section
}

func (a application) execute(ctx context.Context, day, cmd string, args []string, now time.Time) (*state, error) {
	cmd = normalizeProjectCommand(cmd)
	if cmd == "status" || cmd == "ls" {
		if len(args) != 0 {
			return nil, errors.New("unexpected arguments")
		}
		s, err := a.store.load(ctx)
		if err != nil {
			return nil, err
		}
		s.fill(day)
		return s, nil
	}
	switch cmd {
	case "section", "routine-section", "move-section", "routine-place":
		relative := cmd == "move-section" || cmd == "routine-place"
		if len(args) != 2 && !(relative && len(args) == 4) {
			usage := "ID SECTION|-"
			if relative {
				usage += " [before|after ID]"
			}
			return nil, fmt.Errorf("use %s %s", cmd, usage)
		}
		if args[1] != "-" {
			if _, ok := sectionByID(a.sections, args[1]); !ok {
				return nil, fmt.Errorf("unknown section %q", args[1])
			}
		}
	}
	s, err := a.store.update(ctx, func(s *state) error {
		if isRoutineCommand(cmd) {
			return s.applyRoutineCommand(cmd, args, a.sections)
		}
		s.fill(day)
		return s.apply(day, cmd, args, now, a.sections)
	})
	if err != nil {
		return nil, err
	}
	s.fill(day)
	return s, nil
}

// addTask places the new task in the same transaction that creates it.
func (a application) addTask(ctx context.Context, day, cmd string, args []string, anchorID string, now time.Time) (*state, string, error) {
	var addedID string
	s, err := a.store.update(ctx, func(s *state) error {
		s.fill(day)
		var anchor *task
		if anchorID != "" {
			var err error
			anchor, err = findTask(s.rows(day), anchorID)
			if err != nil {
				return err
			}
		}
		if err := s.apply(day, cmd, args, now, a.sections); err != nil {
			return err
		}
		added := s.Tasks[len(s.Tasks)-1]
		addedID = added.ID
		if anchor != nil {
			added.SectionID = taskSection(anchor, a.sections, now)
			s.Tasks = s.Tasks[:len(s.Tasks)-1]
			s.insertAfter(anchor, []*task{added})
		}
		return nil
	})
	return s, addedID, err
}

func (a application) linkProjectNote(ctx context.Context, project, path string) (*state, error) {
	return a.store.update(ctx, func(s *state) error {
		current := s.ProjectNotes[project]
		if current != "" && current != path {
			return errors.New("the project's note link changed while Vim was open")
		}
		if s.ProjectNotes == nil {
			s.ProjectNotes = make(map[string]string)
		}
		s.ProjectNotes[project] = path
		s.Schema = max(s.Schema, projectNotesSchema)
		return nil
	})
}

func (a application) applyRoutineEstimates(ctx context.Context, changes []routineEstimateChange, now time.Time) (*state, error) {
	return a.store.update(ctx, func(s *state) error {
		current := make(map[string]routineEstimateChange)
		for _, change := range s.routineEstimateChanges(now) {
			current[change.id] = change
		}
		for _, change := range changes {
			if current[change.id] != change {
				return errors.New("routine estimates or history changed; reopen the preview")
			}
			r := s.Routines[change.id]
			value := float64(change.after)
			r.Minutes = &value
			s.Routines[change.id] = r
		}
		return nil
	})
}
