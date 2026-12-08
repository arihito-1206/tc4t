package main

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// contiguousStart uses the latest recorded end on the current local day.
func (s *state) contiguousStart(now time.Time) time.Time {
	year, month, day := now.Date()
	midnight := time.Date(year, month, day, 0, 0, 0, 0, now.Location())
	var latest time.Time
	for _, task := range s.Tasks {
		if task.Deleted {
			continue
		}
		for _, interval := range task.Sessions {
			end := interval.End
			if end != nil && !interval.Start.IsZero() && !end.Before(interval.Start) &&
				!end.Before(midnight) && !end.After(now) && end.After(latest) {
				latest = *end
			}
		}
	}
	if latest.IsZero() {
		return now
	}
	return latest
}

func parseScheduledStart(value string) (string, error) {
	if value == "-" {
		return "", nil
	}
	if len(value) != 4 {
		return "", errors.New("enter four digits (HHMM)")
	}
	at := value[:2] + ":" + value[2:]
	if !validSectionTime(at) {
		return "", errors.New("enter a valid HHMM time")
	}
	return at, nil
}

func (s *state) setStart(t *task, args []string, now time.Time) error {
	if len(args) < 1 || len(args) > 2 {
		return errInvalidCommand
	}
	start, err := parseDatedTime(t.Day, strings.Join(args, " "), now)
	if err != nil {
		return err
	}
	if start.After(now) || t.Day > now.Format(dateLayout) {
		return errors.New("start cannot be in the future")
	}
	if len(t.Sessions) > 0 {
		old := &t.Sessions[0]
		if old.End != nil && start.After(*old.End) {
			return errors.New("start cannot be after end")
		}
		old.Start = start
	} else {
		if s.running() != nil {
			return errors.New("finish the running task first")
		}
		t.State = "running"
		t.Sessions = append(t.Sessions, session{Start: start})
	}
	return nil
}

func (s *state) setEnd(t *task, args []string, now time.Time) error {
	if len(args) < 1 || len(args) > 2 || (len(args) == 2 && len(args[0]) != len(dateLayout)) {
		return errInvalidCommand
	}
	index := len(t.Sessions) - 1
	if index < 0 {
		return errors.New("task has no recorded execution intervals")
	}
	selected := &t.Sessions[index]
	if args[0] == "-" {
		if t.State != "done" || selected.End == nil {
			return errors.New("only the last interval of a completed task can be resumed")
		}
		if t.Day > now.Format(dateLayout) {
			return errors.New("cannot resume a task scheduled for a future day")
		}
		if s.running() != nil {
			return errors.New("finish the running task first")
		}
		selected.End = nil
		t.State = "running"
		return nil
	}
	var end time.Time
	if len(args) == 1 && len(args[0]) < 4 {
		minutes, err := strconv.ParseUint(args[0], 10, 16)
		if err != nil {
			return errors.New("enter minutes (1–3 digits), HHMM, or -")
		}
		if selected.Start.IsZero() {
			return errors.New("interval has no recorded start")
		}
		end = selected.Start.Add(time.Duration(minutes) * time.Minute)
	} else {
		date := now
		if selected.End != nil {
			date = *selected.End
		}
		var err error
		end, err = parseDatedTime(date.In(now.Location()).Format(dateLayout), strings.Join(args, " "), now)
		if err != nil {
			return err
		}
	}
	if end.Before(selected.Start) || end.After(now) {
		return errors.New("end must be between this interval's start and now")
	}
	if selected.End == nil && t.State == "running" {
		t.State = "done"
	}
	selected.End = &end
	return nil
}

func parseDatedTime(day, clock string, now time.Time) (time.Time, error) {
	fields := strings.Fields(clock)
	if len(fields) == 2 {
		day, clock = fields[0], fields[1]
		if _, err := time.Parse(dateLayout, day); err != nil {
			return time.Time{}, errors.New("enter a valid date (YYYY-MM-DD)")
		}
	}
	return parseTime(day, clock, now)
}
