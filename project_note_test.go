package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectNotePaths(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	file := filepath.Join(outside, "Target.md")
	if err := os.WriteFile(file, []byte("# Target\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(root, "Escape.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "Escape")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../Target.md", file, "Escape.md", "Escape/New.md", "New.txt"} {
		if _, err := resolveProjectNote(root, path, true); err == nil {
			t.Errorf("accepted unsafe note path %q", path)
		}
	}
	if _, err := resolveProjectNote(root, "New note.md", false); err == nil {
		t.Fatal("opening a missing linked note should fail")
	}
	if _, err := resolveProjectNote(root, "New note.md", true); err != nil {
		t.Fatal(err)
	}
}

func TestProjectNoteLinkPersistsOnlyAfterFileExists(t *testing.T) {
	root := t.TempDir()
	repo := repository{path: filepath.Join(t.TempDir(), "tasks.json")}
	m := terminal{app: application{store: repo}, projectNotesRoot: root}
	result := projectNoteClosed{project: "Example Project", path: "My note.md"}
	m.finishProjectNote(result)
	if _, err := os.Stat(repo.path); !os.IsNotExist(err) {
		t.Fatalf("an unsaved note caused a write: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, result.path), []byte("# My note\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.finishProjectNote(result)
	if m.notice != "Project note linked." {
		t.Fatal(m.notice)
	}
	// Other commands rewrite the snapshot.
	if _, err := repo.update(t.Context(), func(s *state) error { return nil }); err != nil {
		t.Fatal(err)
	}
	s, err := repo.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if s.Schema != projectNotesSchema || s.ProjectNotes[result.project] != result.path {
		t.Fatalf("link was lost after rewrite: schema %d, notes %v", s.Schema, s.ProjectNotes)
	}
}

func TestProjectNoteRejectsRelinking(t *testing.T) {
	m := terminal{
		day: "2026-12-04",
		data: &state{
			Tasks:        []*task{{ID: "task", Day: "2026-12-04", State: "pending", Project: "Example"}},
			ProjectNotes: map[string]string{"Example": "Original.md"},
		},
	}
	if cmd, err := m.openProjectNote("", "Replacement.md"); cmd != nil || err == nil || err.Error() != "note already linked; use :project-note to open it" {
		t.Fatalf("expected relink rejection, got %v", err)
	}
}
