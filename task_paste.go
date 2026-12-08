package main

import (
	"context"
	"errors"
	"slices"
	"time"
)

type taskCopy struct {
	recipe                   []recipeStep
	title, category, project string
	estimate                 float64
	estimated                bool
}

func snapshotTask(t *task) taskCopy {
	snapshot := taskCopy{recipe: freshRecipe(t.Recipe), title: t.Title, category: t.Category, project: t.Project}
	if t.Minutes != nil {
		snapshot.estimate, snapshot.estimated = *t.Minutes, true
	}
	return snapshot
}

func (a application) pasteCopies(ctx context.Context, day string, args []string, copies []taskCopy, now time.Time) (*state, error) {
	return a.store.update(ctx, func(s *state) error {
		s.fill(day)
		anchor, sectionID, err := s.pasteDestination(day, args, a.sections, now)
		if err != nil {
			return err
		}
		tasks := make([]*task, 0, len(copies))
		for _, snapshot := range copies {
			var minutes *float64
			if snapshot.estimated {
				minutes = &snapshot.estimate
			}
			tasks = append(tasks, &task{
				ID: identifier(), Day: day, SectionID: sectionID, State: "pending",
				Title: snapshot.title, Minutes: minutes, Category: snapshot.category, Project: snapshot.project,
				Recipe: slices.Clone(snapshot.recipe), Sessions: []session{},
			})
		}
		s.insertAfter(anchor, tasks)
		return nil
	})
}

func (s *state) paste(day string, args []string, sections []section, now time.Time) error {
	index := slices.IndexFunc(s.Deletions, func(batch deletion) bool { return batch.Cut })
	if index < 0 {
		return errors.New("no tasks to paste")
	}
	batch := s.Deletions[index]
	anchor, sectionID, err := s.pasteDestination(day, args, sections, now)
	if err != nil {
		return err
	}
	ids := batch.idSet()
	byID := make(map[string]*task, len(batch.IDs))
	for _, t := range s.Tasks {
		if t.Deleted && t.Day == batch.Day && ids[t.ID] {
			byID[t.ID] = t
		}
	}
	moving := make([]*task, 0, len(batch.IDs))
	for _, id := range batch.IDs {
		t := byID[id]
		if t == nil || t.State != "pending" || len(t.Sessions) > 0 {
			return errors.New("only unstarted tasks can be pasted; use U on the original day to restore")
		}
		moving = append(moving, t)
	}
	s.Tasks = slices.DeleteFunc(s.Tasks, func(t *task) bool { return t.Deleted && t.Day == batch.Day && ids[t.ID] })
	for _, t := range moving {
		t.Day, t.SectionID, t.Deleted = day, sectionID, false
	}
	s.insertAfter(anchor, moving)
	s.Deletions = slices.Delete(s.Deletions, index, index+1)
	return nil
}

func (s *state) pasteDestination(day string, args []string, sections []section, now time.Time) (*task, string, error) {
	var anchor *task
	sectionID := ""
	switch {
	case len(args) == 0:
	case len(args) == 2 && args[0] == "after":
		t, err := findTask(s.rows(day), args[1])
		if err != nil {
			return nil, "", err
		}
		anchor = t
		sectionID = taskSection(t, sections, now)
	case len(args) == 2 && args[0] == "section":
		if _, ok := sectionByID(sections, args[1]); !ok {
			return nil, "", errors.New("unknown section")
		}
		sectionID = args[1]
	default:
		return nil, "", errInvalidCommand
	}
	if sec, ok := sectionByID(sections, sectionID); ok && sectionEnded(sec, day, now) {
		return nil, "", errors.New("destination section has already ended")
	}
	return anchor, sectionID, nil
}

func (s *state) insertAfter(anchor *task, tasks []*task) {
	at := len(s.Tasks)
	if anchor != nil {
		if anchor.State == "pending" {
			at = slices.Index(s.Tasks, anchor) + 1
		} else {
			at = 0
		}
	}
	s.Tasks = slices.Insert(s.Tasks, at, tasks...)
}
