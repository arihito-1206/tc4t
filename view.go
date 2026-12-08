package main

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"

	"github.com/mattn/go-runewidth"
)

func duration(d time.Duration) string {
	seconds := int64(d / time.Second)
	return fmt.Sprintf("%02d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
}

func roundedMinutes(minutes float64) int {
	return int(math.Round(minutes))
}

func estimateColumn(minutes *float64) string {
	if minutes == nil {
		return "-"
	}
	total := roundedMinutes(*minutes)
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

func estimateLabel(m *float64) string {
	if m == nil {
		return "-"
	}
	return fmt.Sprintf("%dm", roundedMinutes(*m))
}

// Treat stored text as terminal content, never as terminal instructions.
func terminalText(value string, multiline bool) string {
	return strings.Map(func(r rune) rune {
		if multiline && r == '\n' {
			return r
		}
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}

func title(t *task) string {
	return categoryTitle(t.Title, t.Category)
}

var categoryIcons = map[string]string{
	"work": "💼", "仕事": "💼",
	"home": "🏠", "家事": "🏠",
	"hobby": "🎨", "趣味": "🎨",
	"study": "📚", "学習": "📚",
	"rest": "☕", "休憩": "☕",
	"meal": "🍖", "食事": "🍖",
	"family": "👪", "家族": "👪", "育児": "👪",
}

func categoryTitle(name, category string) string {
	if name == "" {
		name = "(untitled)"
	}
	icon := categoryIcons[strings.ToLower(category)]
	if category != "" && icon == "" {
		icon = "🏷"
	}
	if icon != "" {
		return icon + " " + terminalText(name, false)
	}
	return terminalText(name, false)
}

func dateWithWeekday(day string) string {
	date, err := time.Parse(dateLayout, day)
	if err != nil {
		return day
	}
	return date.Format(dateLayout + " (Mon)")
}

func timeLabel(t time.Time, day string, location *time.Location) string {
	t = t.In(location)
	if t.Format(dateLayout) != day {
		return t.Format("01/02 15:04")
	}
	return t.Format("15:04")
}

func scheduledStartPrefix(at string) string {
	if at != "" && validSectionTime(at) {
		return "@" + at + " "
	}
	return ""
}

func row(t *task, day string, now time.Time, width int, name, projectLabel, forecastColumn string) string {
	label := map[string]string{"pending": "Pending", "running": "Running", "done": "Done"}[t.State]
	start, end := "-", "-"
	if len(t.Sessions) > 0 {
		start = timeLabel(t.Sessions[0].Start, day, now.Location())
		last := t.Sessions[len(t.Sessions)-1]
		if t.State == "done" && last.End != nil {
			end = timeLabel(*last.End, day, now.Location())
		}
		if t.legacyPaused() {
			label = "Paused"
		}
	}
	scheduled, ellipsis := scheduledStartPrefix(t.ScheduledStart), "..."
	if scheduled != "" {
		width -= len(scheduled)
		if width < 6 {
			projectLabel, ellipsis = "", "…"
		}
	}
	if projectLabel == "" {
		name = runewidth.Truncate(name, width, ellipsis)
	} else {
		projectWidth := runewidth.StringWidth(projectLabel)
		if projectWidth >= width {
			name = runewidth.Truncate(projectLabel, width, "...")
		} else {
			available := width - projectWidth - 1
			name = strings.TrimSpace(runewidth.Truncate(name, available, "...") + " " + projectLabel)
		}
	}
	name = scheduled + runewidth.FillRight(name, width)
	return fmt.Sprintf("%-7s  %s  %6s  %s%-11s  %-11s  %s", label, name, estimateColumn(t.Minutes), forecastColumn, start, end, duration(elapsed(t, now)))
}

type taskOutput struct {
	*task
	Elapsed   float64  `json:"elapsed_seconds"`
	Remaining *float64 `json:"remaining_seconds"`
}

type output struct {
	Day       string       `json:"day"`
	Tasks     []taskOutput `json:"tasks"`
	Running   *taskOutput  `json:"running"`
	Next      *taskOutput  `json:"next"`
	Remaining float64      `json:"remaining_seconds"`
	Unknown   int          `json:"unestimated_count"`
	Finish    time.Time    `json:"finish_at"`
	Available bool         `json:"forecast_available"`
	Routines  []routine    `json:"routines"`
}

func formatTask(t *task, now time.Time) taskOutput {
	item := taskOutput{task: t, Elapsed: elapsed(t, now).Seconds()}
	if t.State == "done" || t.Minutes != nil {
		left := 0.0
		if t.State != "done" {
			left = max(0, *t.Minutes*60-item.Elapsed)
		}
		item.Remaining = &left
	}
	return item
}

type startForecast struct {
	at      time.Time
	partial bool // Preceding work with unknown duration was omitted.
}

func forecastLabel(task *task, forecast startForecast, width int, location *time.Location) string {
	label := "~" + timeLabel(forecast.at, task.Day, location)
	if forecast.partial {
		label += "?"
		if len(label) > width {
			label = strings.TrimPrefix(label, "~")
		}
	}
	if task.ScheduledStart == "" {
		return label
	}
	at, err := time.ParseInLocation(dateLayout+" 15:04", task.Day+" "+task.ScheduledStart, location)
	if err != nil {
		return label
	}
	late := forecast.at.Truncate(time.Minute).Sub(at) / time.Minute
	if late <= 0 {
		return label
	}
	overrun := fmt.Sprintf("+%dm", late)
	if len(label)+1+len(overrun) > width {
		if forecast.partial {
			overrun += "?"
		}
		return overrun
	}
	return label + " " + overrun
}

// expectedStarts follows the full day's pending order after the active task.
func expectedStarts(rows []*task, running *task, now time.Time) map[string]startForecast {
	cursor := startForecast{at: now}
	if running != nil {
		active := formatTask(running, now)
		if active.Remaining == nil || *active.Remaining <= 0 {
			cursor.partial = true
		} else {
			cursor.at = cursor.at.Add(time.Duration(*active.Remaining * float64(time.Second)))
		}
	}

	starts := make(map[string]startForecast)
	for _, task := range rows {
		if task.State != "pending" {
			continue
		}
		starts[task.ID] = cursor
		item := formatTask(task, now)
		if item.Remaining == nil {
			cursor.partial = true
			continue
		}
		cursor.at = cursor.at.Add(time.Duration(*item.Remaining * float64(time.Second)))
	}
	return starts
}

func (s *state) output(day string, now time.Time) output {
	o := outputForRows(day, now, s.rows(day), s.running())
	o.Routines = make([]routine, 0, len(s.Order))
	for _, id := range s.Order {
		o.Routines = append(o.Routines, s.Routines[id])
	}
	return o
}

func outputForRows(day string, now time.Time, rows []*task, running *task) output {
	o := output{Day: day, Tasks: make([]taskOutput, 0, len(rows)), Available: day == now.Format(dateLayout)}
	for _, t := range rows {
		item := formatTask(t, now)
		o.Tasks = append(o.Tasks, item)
		if t.State == "pending" && o.Next == nil {
			o.Next = &item
		}
		if item.Remaining == nil {
			o.Unknown++
		} else {
			o.Remaining += *item.Remaining
		}
	}
	if t := running; t != nil {
		item := formatTask(t, now)
		o.Running = &item
		o.Available = o.Available && t.Day == day
	}
	o.Finish = now.Add(time.Duration(o.Remaining * float64(time.Second)))
	return o
}

func summary(s *state, day string, now time.Time) string {
	return renderSummary(s.output(day, now), now)
}

func renderSummary(o output, now time.Time) string {
	focus := "Ready"
	if o.Running != nil {
		focus = title(o.Running.task) + "    " + duration(elapsed(o.Running.task, now))
	}
	next, finish := "-", "-"
	if o.Next != nil {
		next = title(o.Next.task) + " / " + estimateLabel(o.Next.Minutes)
	}
	if o.Available {
		finish = timeLabel(o.Finish, o.Day, now.Location())
		if o.Unknown > 0 {
			finish += fmt.Sprintf(" (+%d unestimated)", o.Unknown)
		}
	}
	return fmt.Sprintf("%s\nNext %s | Day ends %s", focus, next, finish)
}
