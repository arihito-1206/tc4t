package main

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type inputSuggestion struct {
	label  string
	input  string
	source *task
}

type estimateSuggestion struct {
	prefix string
	choice inputSuggestion
}

func (m *terminal) openEstimate(prefix, title, routineID string) {
	m.openCommand(prefix)
	average, count := m.data.estimateFromHistory(title, routineID, m.now)
	if count == 0 {
		return
	}
	value := fmt.Sprint(average)
	if _, err := minutes(value); err != nil {
		return
	}
	label := fmt.Sprintf("%dm · Average of %d completed logs", average, count)
	if count == 1 {
		label = fmt.Sprintf("%dm · Last completed log", average)
	}
	m.estimateHint = &estimateSuggestion{
		prefix: strings.TrimSpace(prefix),
		choice: inputSuggestion{label: label, input: prefix + value},
	}
}

func (m terminal) inputSuggestions() []inputSuggestion {
	if m.mode == modeSearch || m.endEdit != nil {
		return nil
	}
	if m.fieldEdit != nil {
		if m.fieldEdit.field == "project" {
			return m.projectSuggestions("", m.input, m.fieldEdit.current)
		}
		return nil
	}
	if hint := m.estimateHint; hint != nil && strings.TrimSpace(m.input) == hint.prefix {
		return []inputSuggestion{hint.choice}
	}
	command, body, found := strings.Cut(strings.TrimLeft(m.input, " "), " ")
	if !found && m.mode == modeCommand {
		return commandSuggestions(command)
	}
	if found && m.isProjectInput() {
		body = strings.TrimLeft(body, " ")
		target, query, separated := strings.Cut(body, " ")
		if normalizeProjectCommand(command) == "routine-project" {
			r, ok := m.data.Routines[target]
			if ok {
				return m.projectSuggestions(command+" "+target+" ", query, r.Project)
			}
			return nil
		}
		if !separated && target != "@" {
			target, query = "@", target
		}
		var current string
		if target == "@" {
			if t := m.target(); t != nil {
				current = t.Project
			}
		} else if t, err := findTask(m.data.rows(m.day), target); err == nil {
			current = t.Project
		}
		return m.projectSuggestions(command+" "+target+" ", query, current)
	}
	words := strings.Fields(m.input)
	if len(words) >= 2 && words[0] == "routine" {
		return m.routineRepeatSuggestions(words)
	}
	if len(words) >= 3 && normalizeProjectCommand(words[0]) == "rename" {
		prefix := words[0] + " " + words[1] + " "
		query := strings.Join(words[2:], " ")
		var matches []inputSuggestion
		for _, task := range m.matchingTaskTitles(query) {
			matches = append(matches, inputSuggestion{label: task.Title, input: prefix + task.Title})
		}
		return matches
	}
	return m.addSuggestions()
}

func commandSuggestions(prefix string) []inputSuggestion {
	const limit = 5
	var matches []inputSuggestion
	for _, guide := range commandGuides {
		name, _, _ := strings.Cut(guide.syntax, " ")
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		choice := inputSuggestion{label: name + " · " + guide.hint, input: name + " "}
		if name == prefix {
			matches = append([]inputSuggestion{choice}, matches...)
		} else if len(matches) < limit {
			matches = append(matches, choice)
		}
	}
	return matches[:min(len(matches), limit)]
}

func (m terminal) isProjectInput() bool {
	if m.mode != modeCommand || m.endEdit != nil {
		return false
	}
	if m.fieldEdit != nil {
		return m.fieldEdit.field == "project"
	}
	command, _, found := strings.Cut(strings.TrimLeft(m.input, " "), " ")
	if !found {
		return false
	}
	switch normalizeProjectCommand(command) {
	case "project", "routine-project":
		return true
	}
	return false
}

func (m terminal) projectSuggestions(prefix, input, current string) []inputSuggestion {
	const limit = 5
	query := strings.ToLower(strings.TrimSpace(input))
	seen := make(map[string]bool)
	var matches []inputSuggestion
	add := func(project string, current bool) {
		if project == "" || project == "-" || strings.ContainsFunc(project, unicode.IsControl) ||
			!containsFold(project, query) {
			return
		}
		key := strings.ToLower(project)
		if seen[key] {
			return
		}
		seen[key] = true
		label := project
		if current {
			label += " · Current"
		}
		matches = append(matches, inputSuggestion{label: label, input: prefix + project})
	}
	add(current, true)
	for i := len(m.data.Tasks) - 1; i >= 0 && len(matches) < limit; i-- {
		t := m.data.Tasks[i]
		if !t.Deleted && t.Day <= m.day {
			add(t.Project, false)
		}
	}
	for i := len(m.data.Order) - 1; i >= 0 && len(matches) < limit; i-- {
		add(m.data.Routines[m.data.Order[i]].Project, false)
	}
	if query == "" || query == "-" {
		matches = append(matches, inputSuggestion{label: "- · Clear project", input: prefix + "-"})
	}
	return matches
}

// addSuggestions inherits the estimate unless the user supplied one.
func (m terminal) addSuggestions() []inputSuggestion {
	body, ok := strings.CutPrefix(m.input, "add ")
	if !ok {
		return nil
	}
	prefix := "add "
	explicitEstimate := false
	body = strings.TrimLeft(body, " ")
	if first, rest, spaced := strings.Cut(body, " "); spaced {
		if _, err := minutes(first); err == nil {
			prefix += first + " "
			explicitEstimate = true
			body = strings.TrimLeft(rest, " ")
		}
	}
	var matches []inputSuggestion
	for _, t := range m.matchingTaskTitles(body) {
		candidate := inputSuggestion{label: t.Title, input: prefix + t.Title, source: t}
		if t.Minutes != nil {
			candidate.label += " · " + estimateLabel(t.Minutes)
			if !explicitEstimate {
				candidate.input = fmt.Sprintf("add %d %s", roundedMinutes(*t.Minutes), t.Title)
			}
		} else if first, _, _ := strings.Cut(t.Title, " "); !explicitEstimate && looksLikeEstimate(first) {
			// "add 10 push-ups" would read 10 as minutes; "-" keeps it a title.
			candidate.input = "add - " + t.Title
		}
		matches = append(matches, candidate)
	}
	return matches
}

// matchingTaskTitles prefers prefix matches and keeps the newest task for each title.
func (m terminal) matchingTaskTitles(input string) []*task {
	query := strings.ToLower(strings.TrimLeftFunc(input, unicode.IsSpace))
	if query == "" {
		return nil
	}
	const limit = 5
	var prefixes, partials []*task
	seen := make(map[string]bool)
	for i := len(m.data.Tasks) - 1; i >= 0 && len(prefixes) < limit; i-- {
		t := m.data.Tasks[i]
		if t.Title == "" || t.Deleted || t.Day > m.day {
			continue
		}
		isPrefix := hasPrefixFold(t.Title, query)
		if !isPrefix && (len(partials) == limit || !containsFold(t.Title, query)) {
			continue
		}
		name := strings.ToLower(t.Title)
		if seen[name] {
			continue
		}
		seen[name] = true
		if isPrefix {
			prefixes = append(prefixes, t)
		} else {
			partials = append(partials, t)
		}
	}
	return append(prefixes, partials[:min(len(partials), limit-len(prefixes))]...)
}

// hasPrefixFold compares without allocating; prefix must already be lower case.
func hasPrefixFold(s, prefix string) bool {
	for _, want := range prefix {
		r, size := utf8.DecodeRuneInString(s)
		if size == 0 || unicode.ToLower(r) != want {
			return false
		}
		s = s[size:]
	}
	return true
}

// containsFold is the allocation-free form of Contains(ToLower(s), sub).
func containsFold(s, sub string) bool {
	for {
		if hasPrefixFold(s, sub) {
			return true
		}
		if s == "" {
			return false
		}
		_, size := utf8.DecodeRuneInString(s)
		s = s[size:]
	}
}
