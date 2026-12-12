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
			var _, ok = leafEquals(lhs, testChain(kind, n))
			var skip = inPlaceSkip(lhs)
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
		var skip = inPlaceSkip(testChain(kind, 3*chainCount))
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
	if skip := inPlaceSkip(pairs); skip != 68 {
		t.Errorf("a chain of 100 [next, leaf] levels: skip %d, want 68", skip)
	}
	var fork = []interface{}{testChain("lists", 100), testChain("lists", 100)}
	if skip := inPlaceSkip(fork); skip != -1 {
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
	// A leaf on one side and a pointer to the same number on the other
	// differ, as v1.4.0 found when comparing them inside lists.
	var one = 1.0
	var pointer = &one
	var mixed = func(leaf interface{}) interface{} {
		var v interface{} = "end"
		for i := 0; i < 200; i++ {
			var l interface{} = 1.0
			if i == 150 {
				l = leaf
			}
			v = []interface{}{v, l}
		}
		return v
	}
	var e0 Evaluator
	var want = e0.Compare(reflect.ValueOf([]interface{}{1.0}), reflect.ValueOf([]interface{}{&pointer}))
	var deep = testChain("lists", 4200)
	if got := e0.Compare(reflect.ValueOf([]interface{}{deep, mixed(1.0)}), reflect.ValueOf([]interface{}{deep, mixed(&pointer)})); got != want {
		t.Errorf("a leaf against a pointer beside a chain: %v, want %v as in a plain list", got, want)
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

// Many references to one long chain cost each a bounded walk: inPlaceSkip
// looks at no more than chainCount levels per try, without allocating per
// level.
func TestRepeatedLongChainsAreCheapToMeasure(t *testing.T) {
	var chain = testChain("lists", chainCount)
	if allocs := testing.AllocsPerRun(20, func() { inPlaceSkip(chain) }); allocs > 2 {
		t.Errorf("inPlaceSkip on a chain of %d allocated %v times", chainCount, allocs)
	}
}

// inPlaceSkip on the ends and widths a chain can have: a leaf end and an
// end of only leaves fit with the levels above them, an empty list or a
// level wider than chainWidth ends the chain, and a small non-chain end is
// counted as jsonEquals counts it.
func TestInPlaceSkipChainEnds(t *testing.T) {
	var wrap = func(n int, v interface{}) interface{} {
		for i := 0; i < n; i++ {
			v = []interface{}{v}
		}
		return v
	}
	var cases = []struct {
		name string
		v    interface{}
		want int
	}{
		// 100 levels cost 100, a leaf end 1: the last 63 levels fit.
		{"leaf end", wrap(100, "x"), 100 - 63 - 1},
		// An end of three leaves costs 4: the last 60 levels fit.
		{"end of leaves", wrap(100, []interface{}{"a", "b", "c"}), 100 - 60 - 1},
		// An empty list ends the chain like a leaf, costing 1.
		{"empty end", wrap(100, []interface{}{}), 100 - 63 - 1},
		// A fork of two one-value lists costs 5: the last 59 levels fit.
		{"fork end", wrap(100, []interface{}{[]interface{}{1.0}, []interface{}{"y"}}), 100 - 59 - 1},
		// A level of chainWidth values (three leaves and the chain) is still
		// a level: the end leaf and the last 15 such levels, of cost 4 each,
		// fit; the outer one-value list and the other 85 levels do not.
		{"widest level", wrap(1, func() interface{} {
			var v interface{} = "x"
			for i := 0; i < 100; i++ {
				v = []interface{}{v, "a", "b", "c"}
			}
			return v
		}()), 101 - 15 - 1},
		// A level of five leaves and a chain is wider than chainWidth: the
		// chain above it ends there, at a value too large to count.
		{"wide level", wrap(100, []interface{}{wrap(100, "x"), "a", "b", "c", "d"}), 100 - 1},
		// The same for an object of five values.
		{"wide object level", wrap(100, map[string]interface{}{"next": wrap(100, "x"), "a": 1.0, "b": 1.0, "c": 1.0, "d": 1.0}), 100 - 1},
		// A chain of 1000 one-value levels: only the last 63 fit, however
		// light the levels above them.
		{"long light chain", wrap(1000, "x"), 1000 - 63 - 1},
	}
	for _, c := range cases {
		if got := inPlaceSkip(c.v); got != c.want {
			t.Errorf("%s: skip %d, want %d", c.name, got, c.want)
		}
	}
}

// An object holding a typed list fits the direct comparison in place and is
// not taken for a chain.
func TestSmallNonJSONValuesAreComparedInPlace(t *testing.T) {
	var v = map[string]interface{}{"n": 1.0, "tags": []string{"a", "b"}}
	if equal, ok := leafEquals(v, map[string]interface{}{"n": 1.0, "tags": []string{"a", "b"}}); !ok || !equal {
		t.Errorf("equal=%v ok=%v, want compared in place and equal", equal, ok)
	}
}

// Many references to one long chain measure it once per comparison.
func TestSharedChainsAreMeasuredOnce(t *testing.T) {
	var chain = testChain("lists", chainCount)
	var lhs, rhs = make([]interface{}, 1000), make([]interface{}, 1000)
	for i := range lhs {
		lhs[i], rhs[i] = chain, chain
	}
	var tr tracker
	if !tr.run(reflect.ValueOf(lhs), reflect.ValueOf(rhs), false) {
		t.Fatal("equal lists compared unequal")
	}
	if tr.measured > 4 {
		t.Errorf("1000 references to one chain measured it %d times", tr.measured)
	}
}

// A slice and a shorter slice of the same array are different chains: the
// skip measured for one is not used for the other.
func TestChainSkipsAreKeptPerSlice(t *testing.T) {
	// big is not a chain level (too many values); its first element alone is.
	var big = []interface{}{testChain("lists", 1000), "a", "b", "c", "d", "e"}
	var narrow = big[:1]
	var tr tracker
	if skip := tr.skip(narrow); skip < 0 {
		t.Fatalf("a one-value list heading a chain of 1000: skip %d", skip)
	}
	if skip := tr.skip(big); skip != -1 {
		t.Errorf("the whole slice, not a chain, got skip %d, want -1", skip)
	}
}
