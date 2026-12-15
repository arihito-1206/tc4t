package main

import "fmt"

type listOperator struct {
	count           int
	pending, target string
}

type operatorResult struct {
	key               string
	count             int
	consumed, changed bool
	notice            string
}

// A positive limit enables counts. Only the lists with a clipboard enable y.
func (o *listOperator) handle(key, target string, limit int, yank bool, deleteVerb, hint string) operatorResult {
	if o.pending != "" {
		previous := *o
		*o = listOperator{}
		if key == previous.pending && target != "" && target == previous.target {
			return operatorResult{key: key, count: max(1, previous.count), consumed: true, changed: true}
		}
		return operatorResult{consumed: key == "esc" || key == previous.pending, changed: true}
	}
	if key == "esc" && o.count != 0 {
		*o = listOperator{}
		return operatorResult{consumed: true, changed: true}
	}
	if limit > 0 && len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		digit := int(key[0] - '0')
		if o.count > limit/10 || (o.count == limit/10 && digit > limit%10) {
			o.count = limit
		} else {
			o.count = o.count*10 + digit
		}
		return operatorResult{consumed: true, changed: true, notice: fmt.Sprintf("%d | %s", o.count, hint)}
	}
	if target != "" && (key == "d" || (yank && key == "y")) {
		o.pending, o.target = key, target
		verb := deleteVerb
		if key == "y" {
			verb = "copy"
		}
		return operatorResult{consumed: true, changed: true, notice: fmt.Sprintf("Press %s again to %s | Esc cancels", key, verb)}
	}
	return operatorResult{}
}

func (m *terminal) listOperation(key, target string, limit int, yank bool, deleteVerb, hint string) operatorResult {
	result := m.operator.handle(key, target, limit, yank, deleteVerb, hint)
	if result.changed {
		m.notice = result.notice
	}
	return result
}

func selectedRange[T any](rows []T, selected, count int) []T {
	if selected < 0 || selected >= len(rows) || count < 1 {
		return nil
	}
	return rows[selected : selected+min(count, len(rows)-selected)]
}
