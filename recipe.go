package main

import (
	"context"
	"errors"
	"slices"
)

type recipeStep struct {
	Text string `json:"text"`
	Done bool   `json:"done,omitempty"`
}

func freshRecipe(steps []recipeStep) []recipeStep {
	copy := slices.Clone(steps)
	for i := range copy {
		copy[i].Done = false
	}
	return copy
}

type recipeTarget struct{ taskID, routineID, day string }

func (r recipeTarget) task(s *state) *task {
	for _, t := range s.Tasks {
		if t.ID == r.taskID && t.Day == r.day && !t.Deleted {
			return t
		}
	}
	return nil
}

// Compare the ordered list under the store lock: an index is meaningful only
// for the revision the user saw when they selected the step.
func (a application) saveRecipe(target recipeTarget, before, after []recipeStep) (*state, error) {
	return a.store.update(context.Background(), func(s *state) error {
		s.fill(target.day)
		var current []recipeStep
		var t *task
		var r routine
		if target.routineID != "" {
			var ok bool
			r, ok = s.Routines[target.routineID]
			if !ok {
				return errors.New("routine no longer exists")
			}
			current = r.Recipe
		} else {
			t = target.task(s)
			if t == nil {
				return errors.New("task no longer exists on this day")
			}
			current = t.Recipe
		}
		if !slices.Equal(before, current) {
			return errors.New("recipe changed elsewhere; reopen the recipe before editing")
		}
		if t != nil {
			t.Recipe = after
		} else {
			r.Recipe = after
			s.Routines[target.routineID] = r
		}
		s.Schema = recipeSchema
		return nil
	})
}

// Keep the task order and retain steps only present in the routine, including
// repeated steps with the same label.
func inheritRecipe(taskSteps, routineSteps []recipeStep) []recipeStep {
	steps := freshRecipe(taskSteps)
	remaining := make(map[string]int, len(steps))
	for _, step := range steps {
		remaining[step.Text]++
	}
	for _, step := range routineSteps {
		if remaining[step.Text] > 0 {
			remaining[step.Text]--
			continue
		}
		steps = append(steps, recipeStep{Text: step.Text})
	}
	return steps
}

func checkedRecipeSteps(steps []recipeStep) int {
	count := 0
	for _, step := range steps {
		if step.Done {
			count++
		}
	}
	return count
}
