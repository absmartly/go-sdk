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

// The pair-by-pair comparison of clashing cycles stops at orderedFactor times
// the pairs of the first walk plus orderedFloor, so each candidate costs time
// linear in its size, and a later candidate has the same bound as an earlier
// one.
func TestOrderedComparisonIsBoundedByTheFirstWalk(t *testing.T) {
	for _, n := range []int{30, 300, 3000} {
		var lhs = reflect.ValueOf([]interface{}{orderedCycle(n, func(i int) bool { return i == 0 })})
		var rhs = reflect.ValueOf([]interface{}{orderedCycle(n+1, func(i int) bool { return i != 1 })})
		var tr tracker
		var s = session{budget: sessionBudget}
		if !tr.run(lhs, rhs, false) || !tr.asymmetric {
			t.Fatalf("n=%d: the first walk did not defer to the ordered one", n)
		}
		if tr.orientedEquals(lhs, rhs, &s) {
			t.Fatalf("n=%d: clashing cycles compared equal", n)
		}
		// A short cycle settles its clash within the bound; a long one walks
		// all of it.
		if limit := orderedFactor*tr.steps + orderedFloor; tr.orderedSteps > limit || n >= 300 && tr.orderedSteps != limit {
			t.Errorf("n=%d: ordered walk took %d pairs, want its bound %d (first walk %d)", n, tr.orderedSteps, limit, tr.steps)
		}
	}
}

// Across one session the ordered pairs stop at orderedCeiling, whatever the
// number of clashing cyclic candidates.
func TestOrderedComparisonsStopAtTheSessionCeiling(t *testing.T) {
	var e Evaluator
	var needle = reflect.ValueOf([]interface{}{orderedCycle(3001, func(i int) bool { return i != 1 })})
	var s = session{budget: sessionBudget}
	for i := 0; i < 60; i++ {
		var candidate = reflect.ValueOf([]interface{}{orderedCycle(3000, func(i int) bool { return i == 0 })})
		if result := e.compare(candidate, needle, &s); result != nil {
			t.Fatalf("clashing cycles compared %v", result)
		}
		if s.orderedSpent > orderedCeiling {
			t.Fatalf("after %d candidates, %d ordered pairs, more than %d", i+1, s.orderedSpent, orderedCeiling)
		}
	}
	if s.orderedSpent != orderedCeiling {
		t.Errorf("60 clashing candidates spent %d ordered pairs, want the ceiling %d", s.orderedSpent, orderedCeiling)
	}
}
