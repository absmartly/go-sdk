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
// element and a chain of n values costs O(n), not O(n*leafListLength).
// Lists and objects up to jsonDepth levels are still compared in place.
func TestInPlaceGivesUpAtOnceOnDeepValues(t *testing.T) {
	var lists = func(n int) interface{} {
		var v interface{} = "x"
		for i := 0; i < n; i++ {
			v = []interface{}{v}
		}
		return v
	}
	var objects = func(n int) interface{} {
		var v interface{} = "x"
		for i := 0; i < n; i++ {
			v = map[string]interface{}{"k": v}
		}
		return v
	}
	for name, chain := range map[string]func(int) interface{}{"lists": lists, "objects": objects} {
		var budget = leafListLength
		jsonEquals(chain(1000), chain(1000), &budget, 0)
		if budget != jsonTooDeep {
			t.Errorf("a chain of 1000 %s left budget %d, want jsonTooDeep", name, budget)
		}
		if equal, ok := leafEquals(chain(jsonDepth), chain(jsonDepth)); !ok || !equal {
			t.Errorf("%s %d levels deep: equal=%v ok=%v, want compared in place and equal", name, jsonDepth, equal, ok)
		}
		if _, ok := leafEquals(chain(jsonDepth+1), chain(jsonDepth+1)); ok {
			t.Errorf("%s %d levels deep, past jsonDepth, were compared in place", name, jsonDepth+1)
		}
	}
	if jsonDepth < 24 || jsonDepth > 48 {
		t.Errorf("jsonDepth %d: decoded values of up to 24 levels must stay in place, and deep chains must not cost each level many steps", jsonDepth)
	}
}

// Below a pair the in-place comparison found too deep, the next jsonDepth
// levels are not tried in place again: a deep chain of objects or lists
// is tried in place once every jsonDepth levels, not at every level.
func TestDeepChainsAreTriedInPlaceOncePerJSONDepth(t *testing.T) {
	for _, kind := range []string{"lists", "objects"} {
		var mk = func(n int) interface{} {
			var v interface{} = "x"
			for i := 0; i < n; i++ {
				if kind == "lists" {
					v = []interface{}{v}
				} else {
					v = map[string]interface{}{"k": v}
				}
			}
			return v
		}
		const n = 20000
		var tr tracker
		if !tr.run(reflect.ValueOf([]interface{}{mk(n)}), reflect.ValueOf([]interface{}{mk(n)}), false) {
			t.Fatalf("%s: equal chains compared unequal", kind)
		}
		// A try finds the chain too deep jsonDepth+1 levels down, and then
		// jsonDepth levels are skipped: one try per jsonDepth+1 levels.
		if want := n / (jsonDepth + 1); tr.inPlace < want-2 || tr.inPlace > want+2 {
			t.Errorf("%s: a chain of %d was tried in place %d times, want about %d", kind, n, tr.inPlace, want)
		}
	}
}
