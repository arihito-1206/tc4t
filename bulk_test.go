package main

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestParseBulk(t *testing.T) {
	for _, tc := range []struct {
		input, title, start string
		minutes             float64
	}{
		{"1000-1030   朝会 🚀", "朝会 🚀", "10:00", 30},
		{"1330\t30\t1on1 with John", "1on1 with John", "13:30", 30},
		{"15 Read chapter 3", "Read chapter 3", "", 15},
		{"Read  a book", "Read  a book", "", -1},
		{`"100 Days of Code"`, "100 Days of Code", "", -1},
		{"0 Quick check", "Quick check", "", 0},
		{"2350-2400 Wrap up", "Wrap up", "23:50", 10},
		{"1000 Review PR", "Review PR", "", 1000},
	} {
		t.Run(tc.input, func(t *testing.T) {
			drafts, err := parseBulk("\n  " + tc.input + " \n")
			if err != nil || len(drafts) != 1 {
				t.Fatalf("parseBulk: %v, %v", drafts, err)
			}
			d := drafts[0]
			got := -1.0
			if d.minutes != nil {
				got = *d.minutes
			}
			if d.title != tc.title || d.start != tc.start || got != tc.minutes || d.line != 2 {
				t.Fatalf("draft %+v with estimate %v", d, got)
			}
		})
	}
	for _, input := range []string{"2560-2700 Meeting", "1030-1000 Meeting", "1000-1000 Meeting", "-30 Review PR",
		"1000-1030", "2560 30 Meeting", "1000 0", "1000 1.5 Review", "1441 Review", `"unclosed`, "2400-2400 X", "09:00-10:00 Meeting"} {
		t.Run(input, func(t *testing.T) {
			drafts, err := parseBulk("Valid\n\n" + input)
			if err == nil || !strings.Contains(err.Error(), "line 3: ") || drafts != nil {
				t.Fatalf("invalid line returned %v, %v", drafts, err)
			}
		})
	}
}

func TestBulkShiftEnterInsertsNewline(t *testing.T) {
	m, _ := reviewTerminal(t, []*task{})
	m = sectionPress(typeText(sectionPress(m, ':'), "bulk"), tea.KeyEnter)
	m = typeText(m, "First task")
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	m = typeText(next.(terminal), "Second task")
	if got := m.bulk.editor.Value(); got != "First task\nSecond task" || m.bulk.drafts != nil {
		t.Fatalf("Shift+Enter opened the preview or failed to insert a newline: %q", got)
	}
	view := m.View()
	lines := strings.Split(view.Content, "\n")
	if c := view.Cursor; c == nil || c.Shape != tea.CursorBar || c.Position.Y >= len(lines) ||
		!strings.Contains(lines[c.Position.Y], "Second task") {
		t.Fatalf("expected a bar cursor on the second input line, got %+v", view.Cursor)
	}
	m = sectionPress(m, tea.KeyEnter)
	if len(m.bulk.drafts) != 2 {
		t.Fatalf("Enter did not preview both tasks: %s", m.notice)
	}
	if m.View().Cursor != nil {
		t.Fatal("the preview showed a text cursor")
	}
}

func TestBulkPastePreviewCancelAndRegister(t *testing.T) {
	m, repo := reviewTerminal(t, []*task{
		{ID: "ordinary", Title: "Anchor", SectionID: "morning"},
		{ID: "late", Title: "Late meeting", SectionID: "morning", ScheduledStart: "11:00"},
		{ID: "ordinary2", Title: "Keep order", SectionID: "morning"},
		{ID: "early", Title: "Early meeting", SectionID: "morning", ScheduledStart: "10:00"},
	})
	m = sectionPress(m, 'l')
	open := func(m terminal, input string) terminal {
		m = sectionPress(typeText(sectionPress(m, ':'), "bulk"), tea.KeyEnter)
		next, _ := m.Update(tea.PasteMsg{Content: input})
		return sectionPress(next.(terminal), tea.KeyEnter)
	}
	m = open(m, "Good\n1000-1000 Bad")
	if m.bulk.drafts != nil || !strings.Contains(m.notice, "line 2") || !strings.Contains(m.bulk.editor.Value(), "Good") {
		t.Fatalf("invalid paste lost the draft: %q", m.notice)
	}
	m = sectionPress(m, tea.KeyEsc)
	const input = "0900-0915 Earlier\r\n \r\n1000\t30 Early meeting\r\n10 通常 🚀\r\nBook\r\n1330 0 Afternoon\r\n2300 30 Unassigned"
	m = open(m, input)
	if len(m.bulk.drafts) != 6 || !m.bulk.preview.entries[1].duplicate || m.bulk.preview.reordered != 2 ||
		!strings.Contains(m.render(40), "Possible duplicate") {
		t.Fatalf("preview: %+v %s", m.bulk.preview, m.notice)
	}
	m = sectionPress(m, tea.KeyEsc)
	if !strings.Contains(m.bulk.editor.Value(), "Book") {
		t.Fatal("returning to edit lost the draft")
	}
	m = sectionPress(m, tea.KeyEsc)
	s, err := repo.load(t.Context())
	if err != nil || len(s.Tasks) != 4 || s.Tasks[1].ID != "late" {
		t.Fatalf("cancel or invalid input changed the stored tasks: %+v %v", s, err)
	}

	m = sectionPress(open(m, input), tea.KeyEnter)
	s, err = repo.load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, item := range s.Tasks {
		titles = append(titles, item.Title)
		switch item.Title {
		case "Afternoon":
			if item.SectionID != "afternoon" || item.Minutes == nil || *item.Minutes != 0 {
				t.Fatalf("afternoon placement: %+v", item)
			}
		case "Unassigned":
			if item.SectionID != "" {
				t.Fatalf("unassigned placement: %+v", item)
			}
		}
	}
	want := []string{"Anchor", "通常 🚀", "Book", "Earlier", "Early meeting", "Keep order", "Early meeting", "Late meeting", "Afternoon", "Unassigned"}
	if !slices.Equal(titles, want) || !strings.HasPrefix(m.notice, "Added 6") {
		t.Fatalf("got %v (%s), want %v", titles, m.notice, want)
	}
}
