package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

type repository struct{ path string }

const (
	currentSchema      = 2
	projectNotesSchema = 3
	recipeSchema       = 4
)

func decodeState(raw []byte) (*state, error) {
	s := &state{Routines: map[string]routine{}}
	if err := json.Unmarshal(raw, s); err != nil {
		return nil, err
	}
	if (s.Schema < 1 || s.Schema > recipeSchema) || s.Tasks == nil {
		return nil, errors.New("unsupported data format")
	}
	for i, t := range s.Tasks {
		if t == nil || t.ID == "" {
			return nil, fmt.Errorf("invalid task at index %d", i)
		}
		if t.State == "running" && (len(t.Sessions) == 0 || t.Sessions[len(t.Sessions)-1].End != nil) {
			return nil, fmt.Errorf("running task at index %d has no open session", i)
		}
	}
	// Python stored routine order as the order of keys in the JSON object.
	if len(s.Order) == 0 && len(s.Routines) > 0 {
		var source struct{ Routines json.RawMessage }
		if err := json.Unmarshal(raw, &source); err != nil {
			return nil, err
		}
		dec := json.NewDecoder(bytes.NewReader(source.Routines))
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			var value routine
			if err = dec.Decode(&value); err != nil {
				return nil, err
			}
			s.Order = append(s.Order, key.(string))
		}
	}
	if s.Routines == nil {
		s.Routines = map[string]routine{}
	}
	if s.Schema == 1 {
		if err := migrateLegacyProjects(raw, s); err != nil {
			return nil, err
		}
		s.Schema = currentSchema
	}
	return s, nil
}

func migrateLegacyProjects(raw []byte, s *state) error {
	type fields struct {
		Project  json.RawMessage `json:"project"`
		WorkCode string          `json:"work_code"`
	}
	var legacy struct {
		Tasks    []fields          `json:"tasks"`
		Routines map[string]fields `json:"routines"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return err
	}
	// An explicit project (including an empty value) overrides work_code.
	for i, entry := range legacy.Tasks {
		if entry.Project == nil {
			s.Tasks[i].Project = entry.WorkCode
		}
	}
	for id, entry := range legacy.Routines {
		if entry.Project == nil {
			r := s.Routines[id]
			r.Project = entry.WorkCode
			s.Routines[id] = r
		}
	}
	return nil
}

func (r repository) load(ctx context.Context) (*state, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return &state{Schema: currentSchema, Tasks: []*task{}, Routines: map[string]routine{}}, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeState(raw)
}

// Resolve existing file aliases so writers share both the lock and rename target.
func (r repository) dataPath() string {
	if path, err := filepath.EvalSymlinks(r.path); err == nil {
		return path
	}
	return r.path
}

func (r repository) save(s *state) error {
	// Replace the file a symlinked data path points to, and keep its mode.
	path, mode := r.dataPath(), os.FileMode(0600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".taskchute-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	enc := json.NewEncoder(tmp)
	enc.SetIndent("", "  ")
	snapshot := *s
	snapshot.Schema = currentSchema
	if s.Schema == projectNotesSchema || len(s.ProjectNotes) > 0 {
		snapshot.Schema = projectNotesSchema
	}
	if s.Schema == recipeSchema {
		snapshot.Schema = recipeSchema
	}
	err = enc.Encode(snapshot)
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	// Make the rename durable; a failure here does not undo the save.
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		dir.Sync()
		dir.Close()
	}
	return nil
}

func (r repository) withLock(fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(r.path), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(r.dataPath()+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return fn()
}

func (r repository) update(ctx context.Context, change func(*state) error) (*state, error) {
	return r.updateIfChanged(ctx, func(s *state) (bool, error) { return true, change(s) })
}

// updateIfChanged holds the lock across the read, decision, and optional write.
func (r repository) updateIfChanged(ctx context.Context, change func(*state) (bool, error)) (*state, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var result *state
	err := r.withLock(func() error {
		s, err := r.load(ctx)
		if err != nil {
			return err
		}
		changed, err := change(s)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if changed {
			if err := r.save(s); err != nil {
				return err
			}
		}
		result = s
		return nil
	})
	return result, err
}

func (r repository) importFile(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s, err := decodeState(raw)
	if err != nil {
		return err
	}
	return r.withLock(func() error {
		if _, err := os.Stat(r.path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("destination already exists or is inaccessible; choose a new --data path")
		}
		return r.save(s)
	})
}
