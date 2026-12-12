package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

type projectNoteClosed struct {
	project, path string
	err           error
}

func resolveProjectNote(root, relative string, allowNew bool) (string, error) {
	if root == "" {
		return "", errors.New("set project_notes_root in config.json")
	}
	if !fs.ValidPath(relative) || !strings.EqualFold(filepath.Ext(relative), ".md") ||
		strings.ContainsRune(relative, '\\') || strings.ContainsFunc(relative, unicode.IsControl) {
		return "", errors.New("use a relative Markdown path within project_notes_root")
	}
	notePath, err := filepath.Localize(relative)
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve project_notes_root: %w", err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", err
	}
	withinRoot := func(path string) bool {
		rel, err := filepath.Rel(root, path)
		return err == nil && filepath.IsLocal(rel)
	}

	path := filepath.Join(root, notePath)
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", fmt.Errorf("open note folder: %w", err)
	}
	if !withinRoot(parent) {
		return "", errors.New("note folder is outside project_notes_root")
	}
	path = filepath.Join(parent, filepath.Base(path))
	_, err = os.Lstat(path)
	if allowNew && errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	if err != nil {
		return "", fmt.Errorf("open project note: %w", err)
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if !withinRoot(path) {
		return "", errors.New("project note resolves outside project_notes_root")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("project note must be a regular file")
	}
	return path, nil
}

func (m *terminal) openProjectNote(view uiMode, path string) (tea.Cmd, error) {
	var project string
	if view == modeRoutines {
		id := m.routineTarget(m.routineList())
		project = m.data.Routines[id].Project
	} else if task := m.target(); task != nil {
		project = task.Project
	}
	if project == "" {
		return nil, errors.New("select a task or routine with a project")
	}
	linked := m.data.ProjectNotes[project]
	if linked != "" {
		if path != "" && path != linked {
			return nil, errors.New("note already linked; use :project-note to open it")
		}
		path = linked
	} else if path == "" {
		return nil, errors.New("no note linked; use :project-note PATH.md")
	}
	link := linked == ""
	filename, err := resolveProjectNote(m.projectNotesRoot, path, link)
	if err != nil {
		return nil, err
	}
	vim, err := exec.LookPath("vim")
	if err != nil {
		return nil, errors.New("vim was not found in PATH")
	}
	result := projectNoteClosed{project: project}
	if link {
		result.path = path
	}
	return tea.ExecProcess(projectNoteVim(vim, filename, m.data.running()), func(err error) tea.Msg {
		result.err = err
		return result
	}), nil
}

func projectNoteVim(vim, filename string, running *task) *exec.Cmd {
	if running == nil {
		return exec.Command(vim, "--", filename)
	}
	// Vim expands the environment value as text, so the task name isn't Vim code.
	const status = `set laststatus=2 | let &l:statusline = '%<%f %m%r%= Running: %{getenv("TC4T_RUNNING_TASK")} '`
	cmd := exec.Command(vim, "-c", status, "--", filename)
	cmd.Env = append(cmd.Environ(), "TC4T_RUNNING_TASK="+terminalText(running.Title, false))
	return cmd
}

func (m *terminal) finishProjectNote(result projectNoteClosed) {
	if result.err != nil {
		m.notice = "Vim: " + result.err.Error()
		return
	}
	if result.path == "" {
		return
	}
	if _, err := resolveProjectNote(m.projectNotesRoot, result.path, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			m.notice = "Note was not saved; project link was not changed."
		} else {
			m.notice = "Could not link project note: " + err.Error()
		}
		return
	}
	s, err := m.app.store.update(context.Background(), func(s *state) error {
		current := s.ProjectNotes[result.project]
		if current != "" && current != result.path {
			return errors.New("the project's note link changed while Vim was open")
		}
		if s.ProjectNotes == nil {
			s.ProjectNotes = make(map[string]string)
		}
		s.ProjectNotes[result.project] = result.path
		s.Schema = max(s.Schema, projectNotesSchema)
		return nil
	})
	if err != nil {
		m.notice = "Note file is available. Could not save its link: " + err.Error()
		return
	}
	s.fill(m.day)
	m.data = s
	m.notice = "Project note linked."
}
