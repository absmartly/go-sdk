package eval

import (
	"reflect"
	"testing"
)

// orderedCycle is a cycle of n maps, each holding the next under "next"; the
// maps at the places anyAt picks have interface{} keys, the others string
// keys.
func orderedCycle(n int, anyAt func(int) bool) interface{} {
	var nodes = make([]interface{}, n)
	for i := range nodes {
		if anyAt(i) {
			nodes[i] = map[interface{}]interface{}{}
		} else {
			nodes[i] = map[string]interface{}{}
		}
	}
	for i := range nodes {
		var next = nodes[(i+1)%n]
		if m, ok := nodes[i].(map[interface{}]interface{}); ok {
			m["next"] = next
		} else {
			nodes[i].(map[string]interface{})["next"] = next
		}
	}
	return nodes[0]
}

// The pair-by-pair comparisons of cyclic values share one budget across a
// session, so the in operator's needle against many candidates costs no more
// than orderedSteps pairs in all.
func TestOrderedComparisonsShareOneBudget(t *testing.T) {
	var e Evaluator
	var needle = reflect.ValueOf([]interface{}{orderedCycle(301, func(i int) bool { return i != 1 })})
	var s = session{budget: sessionBudget}
	for i := 0; i < 50; i++ {
		var candidate = reflect.ValueOf([]interface{}{orderedCycle(300, func(i int) bool { return i == 0 })})
		if result := e.compare(candidate, needle, &s); result != nil {
			t.Fatalf("clashing cycles compared %v", result)
		}
		if s.orderedSpent > orderedSteps {
			t.Fatalf("after %d candidates, %d ordered pairs, more than %d", i+1, s.orderedSpent, orderedSteps)
		}
	}
	if s.orderedSpent != orderedSteps {
		t.Errorf("50 clashing candidates spent %d ordered pairs, want the whole budget of %d", s.orderedSpent, orderedSteps)
	}
}
