package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func editRecipeCommand(m terminal) terminal {
	return sectionPress(typeText(sectionPress(m, ':'), "recipe-edit"), tea.KeyEnter)
}

func TestRecipeTaskAndRoutineWorkflow(t *testing.T) {
	m, repo := reviewTerminal(t, []*task{{ID: "packing", Title: "Pack bag"}})
	m = sectionPress(editRecipeCommand(m), 'a')
	m = sectionPress(typeText(m, "水筒"), tea.KeyEnter, 'a')
	m = sectionPress(typeText(m, "連絡帳"), tea.KeyEnter, 'K', tea.KeyEsc, 's')
	if m.mode != modeRecipe || !strings.Contains(m.render(80), "1  [ ] 連絡帳") {
		t.Fatalf("start screen: %s (%s)", m.render(80), m.notice)
	}
	m = sectionPress(m, ' ')
	if m.recipe.index != 1 || !m.recipe.steps[0].Done {
		t.Fatalf("checked: %+v", m.recipe)
	}
	m = sectionPress(m, 'e')
	if m.mode != modeCommand || !strings.HasPrefix(m.input, "estimate packing ") {
		t.Fatal("estimate shortcut")
	}
	m = sectionPress(m, tea.KeyEsc, 'r', 'r', 's')
	if !m.execute("routine", "packing", "daily") {
		t.Fatal(m.notice)
	}
	id := m.data.Tasks[0].RoutineID
	template := []recipeStep{{Text: "連絡帳"}, {Text: "水筒"}}
	if !slices.Equal(m.data.Routines[id].Recipe, template) {
		t.Fatal("routine inherited progress or lost order")
	}
	m = sectionPress(m, 'v', 'o')
	if m.mode != modeRoutines {
		t.Fatal("o should be available in the routine list")
	}
	m = editRecipeCommand(m)
	if m.mode != modeRecipe || m.recipe.target.routineID != id {
		t.Fatal("wrong routine recipe")
	}
	for _, ref := range []string{"@", id} {
		m = sectionPress(m, tea.KeyEsc, ':')
		m = sectionPress(typeText(m, "recipe-edit "+ref), tea.KeyEnter)
		if m.mode != modeRecipe || m.recipe.target.routineID != id {
			t.Fatalf("wrong routine recipe for %q", ref)
		}
	}

	m = sectionPress(m, tea.KeyEsc, tea.KeyEsc, 'o')
	if m.mode != "" {
		t.Fatal("o should be available in the task view")
	}
	m.list = true
	m = sectionPress(editRecipeCommand(m), 'R', 'J', tea.KeyEsc)
	if m.mode != modeRecipe || !m.recipe.steps[0].Done || m.recipe.target.taskID != "packing" {
		t.Fatal("lost task on return")
	}
	m = sectionPress(m, 'a')
	m = sectionPress(typeText(m, "しおり"), tea.KeyEnter, tea.KeyEsc)
	loaded, err := repo.load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Schema != recipeSchema || len(loaded.Tasks[0].Recipe) != 3 || !loaded.Tasks[0].Recipe[0].Done {
		t.Fatal("lost task recipe")
	}
	tomorrow := m.now.AddDate(0, 0, 1).Format(dateLayout)
	loaded.fill(tomorrow)
	want := []recipeStep{{Text: "水筒"}, {Text: "連絡帳"}}
	if !slices.Equal(loaded.rows(tomorrow)[0].Recipe, want) {
		t.Fatal("wrong next occurrence recipe")
	}
}

func TestRecipeRejectsConcurrentReorder(t *testing.T) {
	m, _ := reviewTerminal(t, []*task{{ID: "packing", Recipe: []recipeStep{{Text: "A"}, {Text: "B"}}}})
	m = editRecipeCommand(m)
	other := sectionPress(m, 'J')
	if other.recipe.steps[0].Text != "B" {
		t.Fatal(other.notice)
	}
	m = sectionPress(m, ' ')
	if !strings.Contains(m.notice, "changed elsewhere") {
		t.Fatalf("stale check accepted: %s", m.notice)
	}
	m = editRecipeCommand(sectionPress(m, tea.KeyEsc))
	if m.recipe.steps[0] != (recipeStep{Text: "B"}) {
		t.Fatal("reopen did not refresh")
	}
}

func TestRecipeStartCommandOpensChecklist(t *testing.T) {
	m, _ := reviewTerminal(t, []*task{{ID: "task", Title: "Pack", Recipe: []recipeStep{{Text: "Check"}}}})
	m = sectionPress(m, ':')
	m = sectionPress(typeText(m, "start task"), tea.KeyEnter)
	if m.mode != modeRecipe || m.data.running() == nil {
		t.Fatalf("start via command: %s %s", m.mode, m.notice)
	}
}

func TestInlineRecipeAndEditorDeletion(t *testing.T) {
	steps := []recipeStep{{Text: "Bottle"}, {Text: "Notebook"}, {Text: "Keys"}}
	m, repo := reviewTerminal(t, []*task{{ID: "bag", Title: "Pack bag", Recipe: steps}, {ID: "later", Title: "Next errand"}})
	m.list = true
	m = editRecipeCommand(m)
	if m.mode != modeRecipe || m.recipe.inline {
		t.Fatal(":recipe-edit should open the editor")
	}
	m = sectionPress(m, tea.KeyEsc, 's')
	if !m.recipe.inline || m.data.running() == nil {
		t.Fatal("expected inline checklist on start")
	}
	m = sectionPress(m, ' ', 'r', 'r')
	m = sectionPress(typeText(sectionPress(m, ':'), "recipe"), tea.KeyEnter)
	if !m.recipe.inline || m.mode != modeRecipe || !m.recipe.steps[0].Done || m.recipe.index != 1 || m.data.running().ID != "bag" {
		t.Fatal("reopening checklist lost progress or running task")
	}
	m = editRecipeCommand(m)
	if m.mode != modeRecipe || m.recipe.inline {
		t.Fatal("inline :recipe-edit did not open editor")
	}
	m = sectionPress(m, tea.KeyEsc)
	next, _ := m.Update(recipeReveal{taskID: "bag"})
	m = next.(terminal)
	view := m.render(110)
	if detail := strings.Index(view, "└ Recipe 1/3"); detail < 0 || detail > strings.Index(view, "[x] Bottle") {
		t.Fatalf("missing recipe progress above inline steps:\n%s", view)
	}
	row, step, following := strings.LastIndex(view, "Pack bag"), strings.Index(view, "[x] Bottle"), strings.LastIndex(view, "Next errand")
	if row < 0 || step <= row || following <= step {
		t.Fatalf("recipe not nested between tasks:\n%s", view)
	}
	m = sectionPress(m, 'j', ' ', 'i', 'd', 'd')
	m = sectionPress(m, tea.KeyDelete, 'x')
	if len(m.recipe.steps) != 1 {
		t.Fatal("x deleted a recipe step")
	}
	m = sectionPress(m, tea.KeyDelete)
	if len(m.recipe.steps) != 0 {
		t.Fatalf("editor deletion failed: %+v", m.recipe.steps)
	}
	m = sectionPress(m, tea.KeyEsc)
	if strings.Contains(m.render(110), "No steps") {
		t.Fatal("empty checklist placeholder")
	}
	if m.mode != "" || !m.list || m.target().ID != "bag" {
		t.Fatal("did not return to same task row")
	}
	saved, err := repo.load(context.Background())
	if err != nil || len(saved.Tasks[0].Recipe) != 0 || len(saved.Tasks) != 2 {
		t.Fatalf("delete persistence: %v, %v", saved, err)
	}
}

func TestEmptyRecipeStaysCollapsedOnStart(t *testing.T) {
	m, _ := reviewTerminal(t, []*task{{ID: "plain", Title: "Plain"}})
	m.list = true
	m = sectionPress(m, 'r', 'r')
	if m.mode != "" || m.notice != "" {
		t.Fatalf("empty recipe shortcut opened a view or showed a notice: %s %q", m.mode, m.notice)
	}
	m = editRecipeCommand(m)
	if m.mode != modeRecipe || m.recipe.inline || strings.Contains(m.render(100), "No steps") {
		t.Fatal("unexpected empty editor")
	}
	m = sectionPress(m, tea.KeyEsc, 's')
	if m.data.running() == nil || m.mode != "" {
		t.Fatal("empty task opened a recipe")
	}
}

func TestRecipeKeySequences(t *testing.T) {
	m, _ := reviewTerminal(t, []*task{{ID: "bag", Title: "Bag", Recipe: []recipeStep{{Text: "Bottle"}}}})
	m.list = true
	m = sectionPress(m, 'r', 'r')
	if m.mode != modeRecipe || !m.recipe.inline {
		t.Fatal("rr did not open task steps")
	}
	m = sectionPress(m, 'r', 'e')
	if m.mode != modeRecipe || m.recipe.inline {
		t.Fatal("re did not open editor")
	}
	m = sectionPress(m, tea.KeyEsc, 'r', 'r', 'r', tea.KeyEsc, 'm', 'v')
	m = typeText(m, "review")
	if m.input != "mv @ review" {
		t.Fatalf("rename shortcut: %q", m.input)
	}
}

func TestInheritRecipeKeepsOrderAndRoutineExtras(t *testing.T) {
	task := []recipeStep{{"B", true}, {"A", true}, {"B", false}}
	routine := []recipeStep{{"A", false}, {"C", false}, {"B", false}}
	want := []recipeStep{{"B", false}, {"A", false}, {"B", false}, {"C", false}}
	if got := inheritRecipe(task, routine); !slices.Equal(got, want) || !slices.Equal(inheritRecipe(task, got), want) || !task[0].Done {
		t.Fatalf("inherit: %+v", got)
	}
}
func TestRecipeNavigationMatchesTaskView(t *testing.T) {
	for _, key := range []rune{'l', 'L'} {
		m, _ := reviewTerminal(t, []*task{{ID: "bag", Recipe: []recipeStep{{Text: "Bottle"}}}})
		m.list = true
		want := sectionPress(m, key)
		got := sectionPress(m, 'r', 'r', key)
		if got.mode != want.mode || got.list != want.list || got.sectionID != want.sectionID || got.selected != want.selected {
			t.Fatalf("different navigation for %c", key)
		}
	}
}

func TestInlineRecipeOpensTaskNoteAndReturns(t *testing.T) {
	m, _ := reviewTerminal(t, []*task{{ID: "bag", Recipe: []recipeStep{{Text: "Bottle"}, {Text: "Keys"}}}})
	m.list = true
	m = sectionPress(m, 'r', 'r', 'j', 'n')
	if m.mode != modeNote || m.noteID != "bag" {
		t.Fatal("note did not open for recipe task")
	}
	m = sectionPress(m, tea.KeyEsc)
	if m.mode != modeRecipe || !m.recipe.inline || m.recipe.index != 1 {
		t.Fatal("did not restore checklist selection")
	}
}
