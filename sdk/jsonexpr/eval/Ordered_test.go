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

// testChain is a chain of n one-value lists or objects ending in "x".
func testChain(kind string, n int) interface{} {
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

// A chain is compared in place while it fits the in-place budget; past it,
// inPlaceSkip says how many levels below are also too long, so the next try
// is the first level whose rest of the chain fits.
func TestInPlaceSkipsOnlyWhatIsTooLong(t *testing.T) {
	// A chain of n one-value levels ending in a leaf is n+1 values.
	var fits = leafListLength - 1
	for _, kind := range []string{"lists", "objects"} {
		if equal, ok := leafEquals(testChain(kind, fits), testChain(kind, fits)); !ok || !equal {
			t.Errorf("%s %d levels deep: equal=%v ok=%v, want compared in place and equal", kind, fits, equal, ok)
		}
		for _, n := range []int{fits + 1, fits + 2, 100, 1000} {
			var lhs = testChain(kind, n)
			var _, ok, skip = leafCompare(lhs, testChain(kind, n))
			if ok {
				t.Fatalf("%s %d levels deep were compared in place", kind, n)
			}
			if want := n - fits - 1; skip != want {
				t.Errorf("%s %d levels deep: skip %d, want %d", kind, n, skip, want)
			}
			// The level after the skipped ones fits.
			var v = lhs
			for i := 0; i <= skip+1; i++ {
				v, _, _ = chainNext(v)
			}
			if _, ok := leafEquals(v, v); !ok {
				t.Errorf("%s %d levels deep: the level after the skip does not fit", kind, n)
			}
		}
		var _, _, skip = leafCompare(testChain(kind, 3*chainCount), testChain(kind, 3*chainCount))
		if want := chainCount - 1; skip != want {
			t.Errorf("%s %d levels deep: skip %d, want %d", kind, 3*chainCount, skip, want)
		}
	}
	// A level may hold leaves beside the value continuing the chain, which
	// count against the budget; two values that are not leaves end it.
	var pairs interface{} = "x"
	for i := 0; i < 100; i++ {
		pairs = []interface{}{pairs, "x"}
	}
	// Each level costs 2 of the budget, the end leaf 1: the last 31 levels
	// fit, so the first 69 do not.
	if _, _, skip := leafCompare(pairs, pairs); skip != 68 {
		t.Errorf("a chain of 100 [next, leaf] levels: skip %d, want 68", skip)
	}
	var fork = []interface{}{testChain("lists", 100), testChain("lists", 100)}
	if _, _, skip := leafCompare(fork, fork); skip != -1 {
		t.Errorf("a list of two chains: skip %d, want -1", skip)
	}
}

// A chain of n lists or objects is tried in place about once per
// chainCount levels, and one just past the in-place budget once or twice,
// recording only the levels the budget cannot hold.
func TestDeepChainsAreTriedInPlaceRarely(t *testing.T) {
	for _, kind := range []string{"lists", "objects"} {
		for _, c := range []struct{ n, tries, records int }{
			// Tries count the leaf 1.0 beside the chain too.
			{20000, 20000/chainCount + 4, -1},
			{leafListLength, 3, 2},
			{leafListLength + 10, 3, 12},
		} {
			var tr tracker
			var lhs, rhs = testChain(kind, c.n), testChain(kind, c.n)
			// Each side holds the chain and a leaf, so the chain is an element.
			if !tr.run(reflect.ValueOf([]interface{}{lhs, 1.0}), reflect.ValueOf([]interface{}{rhs, 1.0}), false) {
				t.Fatalf("%s: equal chains compared unequal", kind)
			}
			if tr.inPlace > c.tries {
				t.Errorf("%s: a chain of %d was tried in place %d times, want at most %d", kind, c.n, tr.inPlace, c.tries)
			}
			if c.records >= 0 && len(tr.records) > c.records {
				t.Errorf("%s: a chain of %d recorded %d pairs, want at most %d", kind, c.n, len(tr.records), c.records)
			}
		}
	}
}

// A leaf beside the value continuing a long chain is still compared: two
// chains of [next, leaf] lists that differ in one leaf deep inside are
// unequal, on the tracked path, in both orders.
func TestChainsDifferingInALeafBesideTheChain(t *testing.T) {
	var mk = func(n int, at int, leaf string) interface{} {
		var v interface{} = "end"
		for i := 0; i < n; i++ {
			var l = "x"
			if i == at {
				l = leaf
			}
			v = []interface{}{v, l}
		}
		return v
	}
	for _, at := range []int{10, 500, 2500} {
		var lhs, rhs = mk(3000, at, "x"), mk(3000, at, "y")
		var e Evaluator
		if e.Compare(reflect.ValueOf([]interface{}{lhs, 1.0}), reflect.ValueOf([]interface{}{rhs, 1.0})) != nil {
			t.Errorf("chains differing in a leaf at level %d compared equal", at)
		}
		if e.Compare(reflect.ValueOf([]interface{}{rhs, 1.0}), reflect.ValueOf([]interface{}{lhs, 1.0})) != nil {
			t.Errorf("chains differing in a leaf at level %d compared equal (reversed)", at)
		}
		var tr tracker
		if tr.run(reflect.ValueOf([]interface{}{lhs, 1.0}), reflect.ValueOf([]interface{}{rhs, 1.0}), false) {
			t.Errorf("tracked path: chains differing in a leaf at level %d compared equal", at)
		}
	}
}
