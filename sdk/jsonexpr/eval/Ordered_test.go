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

// The bounds keep their documented values, which the CHANGELOG states.
func TestOrderedBoundsAreTheDocumentedOnes(t *testing.T) {
	if orderedFactor != 4 || orderedFloor != 4096 || orderedCeiling != 524288 {
		t.Errorf("ordered bounds %d, %d, %d, want 4, 4096, 524288 as documented", orderedFactor, orderedFloor, orderedCeiling)
	}
}

// A difference only the ordered walk finds is kept for the session: short
// clashing cycles pass the first walk, which joins their maps, and the
// ordered walk settles them unequal within its bound.
func TestOrderedWalkKeepsItsDifference(t *testing.T) {
	var lhs = reflect.ValueOf([]interface{}{orderedCycle(30, func(i int) bool { return i == 0 })})
	var rhs = reflect.ValueOf([]interface{}{orderedCycle(31, func(i int) bool { return i != 1 })})
	var s = session{budget: sessionBudget}
	var tr tracker
	if !tr.run(lhs, rhs, false) || !tr.asymmetric {
		t.Fatal("the first walk did not defer to the ordered one")
	}
	if len(tr.unequal) != 0 {
		t.Fatal("the first walk found a difference")
	}
	if tr.orientedEquals(lhs, rhs, &s) {
		t.Fatal("clashing cycles compared equal")
	}
	if tr.orderedSteps >= orderedFactor*tr.steps+orderedFloor {
		t.Fatal("the ordered walk stopped at its bound instead of finding the difference")
	}
	if len(tr.unequal) == 0 {
		t.Error("the ordered walk's difference was not kept for the session")
	}
}

// A deep chain is not tried in place at every level: one past jsonDepth
// gives up at once, so the in-place check costs a bounded amount per
// element and a chain of n lists costs O(n), not O(n*leafListLength).
func TestInPlaceGivesUpAtOnceOnDeepValues(t *testing.T) {
	var deep interface{} = "x"
	for i := 0; i < 1000; i++ {
		deep = []interface{}{deep}
	}
	var budget = leafListLength
	jsonEquals(deep, deep, &budget, 0)
	if budget != jsonTooDeep {
		t.Fatalf("a chain of 1000 lists left budget %d, want jsonTooDeep", budget)
	}
	// Six levels fit the direct fallback's steps, but are past jsonDepth: the
	// pair takes a step instead of a second in-place try.
	var six interface{} = "x"
	for i := 0; i < jsonDepth+2; i++ {
		six = []interface{}{six}
	}
	if _, ok := leafEquals(six, six); ok {
		t.Error("a list past jsonDepth was compared in place")
	}
	var shallow = []interface{}{[]interface{}{[]interface{}{1.0}}}
	if equal, ok := leafEquals(shallow, []interface{}{[]interface{}{[]interface{}{1.0}}}); !ok || !equal {
		t.Errorf("a 3-level list: equal=%v ok=%v, want compared in place and equal", equal, ok)
	}
}
