package jsonTest

import (
	"fmt"
	"reflect"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/absmartly/go-sdk/sdk/jsonexpr"
	"github.com/absmartly/go-sdk/sdk/jsonexpr/eval"
)

// mixedKeyCandidate is the candidate and needle of a membership whose map
// pairs are all compatible in the order they are compared (interface{} keys
// to interface{} keys, string keys to interface{} or string keys), although
// joining equal maps by transitivity puts an interface{}-keyed map of the
// candidate with a string-keyed map of the needle. When cyclic, each also
// ends with a list holding itself.
func mixedKeyCandidate(cyclic bool) (candidate []interface{}, needle []interface{}) {
	var tag = func() map[string]interface{} { return map[string]interface{}{"tag": "beta"} }
	var anyTag = func() map[interface{}]interface{} { return map[interface{}]interface{}{"tag": "beta"} }
	var c = tag()
	candidate = []interface{}{anyTag(), c, c}
	needle = []interface{}{anyTag(), anyTag(), tag()}
	needle[1] = needle[0]
	if cyclic {
		var x, y = []interface{}{nil}, []interface{}{nil}
		x[0], y[0] = x, y
		candidate, needle = append(candidate, x), append(needle, y)
	}
	return candidate, needle
}

// ringList is a cycle of n single-element lists, each holding the next: as
// values, rings of any lengths are equal, though comparing them pair by pair
// in order pairs each list of one with each list of the other.
func ringList(n int) interface{} {
	var nodes = make([][]interface{}, n)
	for i := range nodes {
		nodes[i] = []interface{}{nil}
	}
	for i := range nodes {
		nodes[i][0] = nodes[(i+1)%n]
	}
	return nodes[0]
}

// An unrelated cycle does not stop compatible map pairs from matching.
func TestMembershipMixedKeyMapsWithACycle(t *testing.T) {
	for _, lengths := range [][2]int{{3, 4}, {11, 12}, {30, 31}, {60, 61}} {
		var candidate, needle = mixedKeyCandidate(false)
		var rings = [2][]interface{}{append(candidate, ringList(lengths[0])), append(needle, ringList(lengths[1]))}
		for _, op := range []string{"in", "contains"} {
			var vars = map[string]interface{}{"h": []interface{}{rings[0]}, "n": rings[1]}
			if !jsonexpr.EvaluateBooleanExpr(membershipExpr(op), vars) {
				t.Errorf("%s: compatible map pairs beside rings of %d and %d lists did not match", op, lengths[0], lengths[1])
			}
		}
	}
	for _, cyclic := range []bool{false, true} {
		var candidate, needle = mixedKeyCandidate(cyclic)
		for _, op := range []string{"in", "contains"} {
			withinBound(t, op, time.Second, func() {
				var vars = map[string]interface{}{"h": []interface{}{candidate}, "n": needle}
				if !jsonexpr.EvaluateBooleanExpr(membershipExpr(op), vars) {
					t.Errorf("%s, cyclic=%v: compatible map pairs did not match", op, cyclic)
				}
			})
		}
		// Reversed, a string-keyed map of the needle meets an interface{}-keyed
		// map of the candidate, which v1.4.0 never matched.
		var vars = map[string]interface{}{"h": []interface{}{needle}, "n": candidate}
		assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr("in"), vars), t)
	}
}

type fieldPair struct{ a, b interface{} }

// fieldPairs is n levels of a node whose two unexported fields hold the same
// box of the node one level down.
func fieldPairs(n int) fieldPair {
	var node = fieldPair{"a", "b"}
	for i := 0; i < n; i++ {
		var boxed interface{} = node
		node = fieldPair{boxed, boxed}
	}
	return node
}

// Shared struct fields cost one comparison each, whichever operand is
// addressable.
func TestCompareSharedStructsInBothOrders(t *testing.T) {
	var evaluator = eval.Evaluator{}
	var left, right = fieldPairs(40), fieldPairs(40)
	var orders = map[string][2]interface{}{
		"pointer, value":   {[]interface{}{&left}, []interface{}{right}},
		"value, pointer":   {[]interface{}{right}, []interface{}{&left}},
		"pointer, pointer": {[]interface{}{&left}, []interface{}{&right}},
		"value, value":     {[]interface{}{left}, []interface{}{right}},
	}
	for name, pair := range orders {
		withinBound(t, name, time.Second, func() {
			assert(0, evaluator.Compare(reflect.ValueOf(pair[0]), reflect.ValueOf(pair[1])), t)
		})
	}
	var other = fieldPair{"a", fieldPairs(39)}
	withinBound(t, "unequal", time.Second, func() {
		assert(nil, evaluator.Compare(reflect.ValueOf([]interface{}{&left}), reflect.ValueOf([]interface{}{other})), t)
		assert(nil, evaluator.Compare(reflect.ValueOf([]interface{}{other}), reflect.ValueOf([]interface{}{&left})), t)
	})
}

type stringerName string

func (s stringerName) String() string { return string(s) }

// Two interface operands holding the same concrete value are equal, whatever
// their declared interface types, as reflect.DeepEqual of their Interface()
// found in v1.4.0.
func TestCompareInterfaceOperandsByConcreteValue(t *testing.T) {
	var evaluator = eval.Evaluator{}
	var same = reflect.ValueOf(struct {
		A interface{}
		B fmt.Stringer
	}{stringerName("beta"), stringerName("beta")})
	assert(0, evaluator.Compare(same.Field(0), same.Field(1)), t)
	assert(0, evaluator.Compare(same.Field(1), same.Field(0)), t)
	var different = reflect.ValueOf(struct {
		A interface{}
		B fmt.Stringer
	}{stringerName("beta"), stringerName("alpha")})
	assert(nil, evaluator.Compare(different.Field(0), different.Field(1)), t)
	var nilStringer = reflect.ValueOf(struct {
		A interface{}
		B fmt.Stringer
	}{stringerName("beta"), nil})
	assert(nil, evaluator.Compare(nilStringer.Field(0), nilStringer.Field(1)), t)
	assert(nil, evaluator.Compare(nilStringer.Field(1), nilStringer.Field(0)), t)
	// Inside a struct, fields of different declared types still differ, as
	// reflect.DeepEqual finds.
	type holder struct{ X interface{} }
	type stringerHolder struct{ X fmt.Stringer }
	assert(nil, evaluator.Compare(reflect.ValueOf(holder{stringerName("beta")}), reflect.ValueOf(stringerHolder{stringerName("beta")})), t)
}

// A list of many candidates whose cycles clash with the needle's key types
// returns; eval's TestOrderedComparisonIsBoundedByTheFirstWalk pins the bound.
func TestMembershipManyClashingCyclesIsBounded(t *testing.T) {
	var needle = keyCycle(301, func(i int) bool { return i != 1 })
	var haystack = make([]interface{}, 50)
	for i := range haystack {
		haystack[i] = keyCycle(300, func(i int) bool { return i == 0 })
	}
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, 10*time.Second, func() {
			assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": haystack, "n": needle}), t)
		})
	}
}

// A valid candidate that needs the ordered comparison still matches after
// many clashing cyclic candidates, wherever it is in the list.
func TestMembershipValidCycleAfterManyClashingCycles(t *testing.T) {
	var shared = keyCycle(101, func(i int) bool { return i != 1 })
	var candidate, needle = mixedKeyCandidate(true)
	var valid = append([]interface{}{shared}, candidate...)
	needle = append([]interface{}{shared}, needle...)
	var misses = make([]interface{}, 50)
	for i := range misses {
		var miss = append([]interface{}{keyCycle(100, func(i int) bool { return i == 0 })}, candidate...)
		misses[i] = miss
	}
	for _, op := range []string{"in", "contains"} {
		for name, haystack := range map[string][]interface{}{
			"valid first": append([]interface{}{valid}, misses...),
			"valid last":  append(append([]interface{}{}, misses...), valid),
		} {
			withinBound(t, op+", "+name, 10*time.Second, func() {
				var vars = map[string]interface{}{"h": haystack, "n": needle}
				if !jsonexpr.EvaluateBooleanExpr(membershipExpr(op), vars) {
					t.Errorf("%s, %s: the valid candidate did not match", op, name)
				}
			})
		}
		withinBound(t, op+", misses only", 10*time.Second, func() {
			var vars = map[string]interface{}{"h": misses, "n": needle}
			assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), vars), t)
		})
	}
}

// A candidate whose ordered comparison stops at its bound records nothing as
// unequal, so a later candidate sharing its parts still matches.
func TestMembershipUnfinishedComparisonRemembersNothing(t *testing.T) {
	var ring = ringList(400)
	var tag = map[string]interface{}{"tag": "beta"}
	var anyTag = map[interface{}]interface{}{"tag": "beta"}
	var needle = []interface{}{anyTag, anyTag, tag, ringList(401)}
	var unfinished = []interface{}{map[interface{}]interface{}{"tag": "beta"}, tag, tag, ring}
	var valid = []interface{}{map[interface{}]interface{}{"tag": "beta"}, anyTag, tag, ring}
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, 10*time.Second, func() {
			var vars = map[string]interface{}{"h": []interface{}{unfinished, valid}, "n": needle}
			if !jsonexpr.EvaluateBooleanExpr(membershipExpr(op), vars) {
				t.Errorf("%s: a candidate after an unfinished comparison did not match", op)
			}
		})
	}
}

// More clashing cyclic candidates than the session's ceiling allows stop at it
// on ordered pairs: the membership returns in bounded time, with no match.
func TestMembershipPathologicalClashingCyclesStopAtTheCeiling(t *testing.T) {
	var needle = keyCycle(301, func(i int) bool { return i != 1 })
	var haystack = make([]interface{}, 400)
	for i := range haystack {
		haystack[i] = keyCycle(300, func(i int) bool { return i == 0 })
	}
	withinBound(t, "in", 10*time.Second, func() {
		assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr("in"), map[string]interface{}{"h": haystack, "n": needle}), t)
	})
}

// On the tracked path, lists of small decoded objects and lists (also nested
// 6 and 20 levels deep), of objects holding objects, and of pointers to short lists compare
// in place: they allocate a few hundred bytes per element at most, not the
// ~10 kilobytes recording each nested pair costs, and differences are found. A
// leading chain deeper than the direct path takes the comparison there at
// once, so a small list measures it.
func TestCompareLargeListsOfSmallValuesPastTheBudget(t *testing.T) {
	const n = 1 << 13
	var shapes = map[string]func(i int) interface{}{
		"objects":            func(i int) interface{} { return map[string]interface{}{"v": float64(i), "w": []interface{}{1.0, "x"}} },
		"objects of objects": func(i int) interface{} { return map[string]interface{}{"v": map[string]interface{}{"w": float64(i)}} },
		"objects 6 levels deep": func(i int) interface{} {
			return map[string]interface{}{"user": map[string]interface{}{"geo": map[string]interface{}{"loc": map[string]interface{}{"city": []interface{}{"Lisbon", []interface{}{float64(i)}}}}}}
		},
		"objects 20 levels deep": func(i int) interface{} {
			var v interface{} = float64(i)
			for d := 0; d < 20; d++ {
				v = map[string]interface{}{"k": v, "s": "x"}
			}
			return v
		},
		"lists 20 levels deep": func(i int) interface{} {
			var v interface{} = float64(i)
			for d := 0; d < 20; d++ {
				v = []interface{}{v, "x"}
			}
			return v
		},
		"pointers to lists": func(i int) interface{} {
			var l = []interface{}{float64(i)}
			return &l
		},
	}
	var evaluator = eval.Evaluator{}
	var measure = func(shape func(int) interface{}, n int) (uint64, []interface{}, []interface{}) {
		var lhs, rhs = []interface{}{deepChain(directDepthPlus)}, []interface{}{deepChain(directDepthPlus)}
		for i := 0; i < n; i++ {
			lhs, rhs = append(lhs, shape(i)), append(rhs, shape(i))
		}
		// The least of a few runs, so allocations elsewhere in the process
		// during one run do not count.
		var least uint64
		for run := 0; run < 3; run++ {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			assert(0, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
			runtime.ReadMemStats(&after)
			if allocated := after.TotalAlloc - before.TotalAlloc; run == 0 || allocated < least {
				least = allocated
			}
		}
		return least, lhs, rhs
	}
	for name, shape := range shapes {
		var small, _, _ = measure(shape, n/4)
		var large, lhs, rhs = measure(shape, n)
		if perElement := int64(large-small) / (n - n/4); perElement > 2048 {
			t.Errorf("%s: comparing on the tracked path allocated %d bytes per element", name, perElement)
		}
		rhs[n] = shape(-1)
		assert(nil, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
	}
	// An object too large to compare in place, holding many small objects:
	// its small values are compared in place too, a few bytes each, where
	// recording each pair would cost hundreds of kilobytes per element.
	var wide = func(i int) interface{} {
		var m = make(map[string]interface{}, 200)
		for k := 0; k < 200; k++ {
			m[strconv.Itoa(k)] = map[string]interface{}{"v": float64(i + k)}
		}
		return m
	}
	var small, _, _ = measure(wide, 64)
	var large, lhs, rhs = measure(wide, 256)
	if perElement := int64(large-small) / 192; perElement > 64<<10 {
		t.Errorf("objects of 200 small objects: comparing on the tracked path allocated %d bytes per element", perElement)
	}
	rhs[256] = wide(-1)
	assert(nil, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
}

// deepChain is a list nested n levels deep, deep enough to take the
// comparison past the direct path.
func deepChain(n int) interface{} {
	var value interface{} = "leaf"
	for i := 0; i < n; i++ {
		value = []interface{}{value}
	}
	return value
}

// On the tracked path, an element pair the in-place comparison cannot settle
// (a decoded list against a typed list or a pointer to one) is still
// compared, as v1.4.0 compared it.
func TestCompareMixedListElementsOnTheTrackedPath(t *testing.T) {
	var floats, typed = make([]interface{}, 70), make([]float64, 70)
	for i := range floats {
		floats[i], typed[i] = float64(i), float64(i)
	}
	var pointed = []interface{}{1.0}
	var cases = []struct {
		name     string
		lhs, rhs interface{}
	}{
		{"decoded and typed strings", []interface{}{"a"}, []string{"a"}},
		{"a list and a pointer to one", []interface{}{1.0}, &pointed},
		{"70 decoded and typed floats", floats, typed},
	}
	var evaluator = eval.Evaluator{}
	for _, c := range cases {
		var lhs = []interface{}{deepChain(directDepthPlus), c.lhs}
		var rhs = []interface{}{deepChain(directDepthPlus), c.rhs}
		if result := evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)); result != 0 {
			t.Errorf("%s: got %v, want 0", c.name, result)
		}
	}
}

// directDepthPlus is a nesting depth past the direct path's.
const directDepthPlus = 4200

type chainNode struct {
	Next *chainNode
	V    string
}

func nodeChain(n int, tail string) *chainNode {
	var head = &chainNode{V: tail}
	for i := 1; i < n; i++ {
		head = &chainNode{Next: head, V: "v"}
	}
	return head
}

// A difference found in one shared Go value is remembered: in over thousands
// of references to one long pointer chain, with a needle that differs only
// at its tail, walks the chain once.
func TestMembershipRepeatsOfALongPointerChain(t *testing.T) {
	var chain = nodeChain(20000, "a")
	var haystack = make([]interface{}, 3000)
	for i := range haystack {
		haystack[i] = chain
	}
	var needle = nodeChain(20000, "b")
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, 5*time.Second, func() {
			assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": haystack, "n": needle}), t)
		})
	}
}

type boxNode struct {
	Next interface{}
	V    string
	Pad  [2]int
}

// boxChain is n structs, each held by value in an interface in the next.
func boxChain(n int, tail string) interface{} {
	var head interface{} = boxNode{V: tail}
	for i := 1; i < n; i++ {
		head = boxNode{Next: head, V: "v"}
	}
	return head
}

// The same holds for a long chain of structs held in interfaces.
func TestMembershipRepeatsOfALongBoxedChain(t *testing.T) {
	var chain = boxChain(5000, "a")
	var haystack = make([]interface{}, 3000)
	for i := range haystack {
		haystack[i] = chain
	}
	var needle = boxChain(5000, "b")
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, 5*time.Second, func() {
			assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": haystack, "n": needle}), t)
		})
	}
}

type structRing struct {
	Next *structRing
	Tag  string
}

func structRingValue(n int, tag string) *structRing {
	var nodes = make([]*structRing, n)
	for i := range nodes {
		nodes[i] = &structRing{Tag: tag}
	}
	for i := range nodes {
		nodes[i].Next = nodes[(i+1)%n]
	}
	return nodes[0]
}

// A struct ring reaches the ordered fallback through strictStep; it must be
// bounded just like a list, map or pointer ring.
func TestMembershipStructRingsWithMixedKeyMapsAreBounded(t *testing.T) {
	var ringA, ringB = structRingValue(1000, "a"), structRingValue(1001, "a")
	var candidate, needle = mixedKeyCandidate(false)
	candidate = append(candidate, ringA)
	needle = append(needle, ringB)
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, 2*time.Second, func() {
			assert(true, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": []interface{}{candidate}, "n": needle}), t)
		})
	}
}

// A difference in one small value of an object too large to compare in
// place is found by the in-place check of that value, on the tracked path,
// in both orders.
func TestCompareOneDifferentValueOfALargeObject(t *testing.T) {
	var object = func(v float64) map[string]interface{} {
		var m = make(map[string]interface{}, 100)
		for k := 0; k < 100; k++ {
			m[strconv.Itoa(k)] = map[string]interface{}{"v": 0.0}
		}
		m["50"] = map[string]interface{}{"v": v}
		return m
	}
	var evaluator = eval.Evaluator{}
	var lhs = []interface{}{deepChain(directDepthPlus), object(1)}
	var rhs = []interface{}{deepChain(directDepthPlus), object(2)}
	assert(nil, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
	assert(nil, evaluator.Compare(reflect.ValueOf(rhs), reflect.ValueOf(lhs)), t)
	assert(0, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf([]interface{}{deepChain(directDepthPlus), object(1)})), t)
}

// One path deeper than the in-place limit does not stop the small values
// beside it from being compared in place: a list of small objects next to
// a deep chain, and lists of chains of any length up to twice the in-place
// budget, allocate a few hundred bytes per element at most on the tracked
// path.
func TestCompareSmallValuesBesideADeepOneStayInPlace(t *testing.T) {
	var chain = func(d int, leaf interface{}) interface{} {
		var v = leaf
		for i := 0; i < d; i++ {
			v = []interface{}{v}
		}
		return v
	}
	var small = func(i int) interface{} { return map[string]interface{}{"a": float64(i), "b": "x"} }
	var shapes = map[string]func(n int) interface{}{
		"a list of small objects beside a deep chain": func(n int) interface{} {
			var l = make([]interface{}, n)
			for i := range l {
				l[i] = small(i)
			}
			return []interface{}{chain(40, "x"), l}
		},
		"an object holding a deep chain and a list of small objects": func(n int) interface{} {
			var l = make([]interface{}, n)
			for i := range l {
				l[i] = small(i)
			}
			return map[string]interface{}{"a": chain(40, "x"), "b": l}
		},
		"a list of chains 31 deep": func(n int) interface{} {
			var l = make([]interface{}, n)
			for i := range l {
				l[i] = chain(31, small(i))
			}
			return l
		},
		"a list of chains 32 deep": func(n int) interface{} {
			var l = make([]interface{}, n)
			for i := range l {
				l[i] = chain(32, small(i))
			}
			return l
		},
		"a list of chains 33 deep": func(n int) interface{} {
			var l = make([]interface{}, n)
			for i := range l {
				l[i] = chain(33, small(i))
			}
			return l
		},
		"a list of chains 40 deep": func(n int) interface{} {
			var l = make([]interface{}, n)
			for i := range l {
				l[i] = chain(40, small(i))
			}
			return l
		},
		"a list of chains 61 deep": func(n int) interface{} {
			var l = make([]interface{}, n)
			for i := range l {
				l[i] = chain(61, small(i))
			}
			return l
		},
		"a list of small objects holding a typed list": func(n int) interface{} {
			var l = make([]interface{}, n)
			for i := range l {
				l[i] = map[string]interface{}{"n": float64(i), "tags": []string{"a", "b"}}
			}
			return l
		},
		"a list of chains 60 deep ending in a fork": func(n int) interface{} {
			var l = make([]interface{}, n)
			for i := range l {
				l[i] = chain(60, []interface{}{[]interface{}{float64(i)}, []interface{}{"y"}})
			}
			return l
		},
		"a list of chains 55 deep ending in a wide object": func(n int) interface{} {
			var l = make([]interface{}, n)
			for i := range l {
				var wide = make(map[string]interface{}, 10)
				for k := 0; k < 10; k++ {
					wide[strconv.Itoa(k)] = float64(i + k)
				}
				l[i] = chain(55, wide)
			}
			return l
		},
		"a list of chains 40 deep ending in two small objects": func(n int) interface{} {
			var l = make([]interface{}, n)
			for i := range l {
				l[i] = chain(40, []interface{}{small(i), small(i + 1)})
			}
			return l
		},
	}
	var evaluator = eval.Evaluator{}
	var measure = func(shape func(int) interface{}, n int) uint64 {
		var lhs = []interface{}{deepChain(directDepthPlus), shape(n)}
		var rhs = []interface{}{deepChain(directDepthPlus), shape(n)}
		var least uint64
		for run := 0; run < 3; run++ {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			assert(0, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
			runtime.ReadMemStats(&after)
			if allocated := after.TotalAlloc - before.TotalAlloc; run == 0 || allocated < least {
				least = allocated
			}
		}
		return least
	}
	// A chain ending in a value too large to compare in place records the
	// few levels above it that do not fit with it; each costs ~1.5 KB.
	var limits = map[string]int64{
		"a list of chains 60 deep ending in a fork":        8 << 10,
		"a list of chains 55 deep ending in a wide object": 8 << 10,
	}
	for name, shape := range shapes {
		const n = 4096
		var limit, ok = limits[name]
		if !ok {
			limit = 2048
		}
		if perElement := int64(measure(shape, n)-measure(shape, n/4)) / (n - n/4); perElement > limit {
			t.Errorf("%s: %d bytes per element on the tracked path", name, perElement)
		}
	}
}

type sharedLink struct {
	Next *sharedLink
	V    float64
}

// linkChain is a fresh acyclic chain of n structs linked by pointers.
func linkChain(n int) *sharedLink {
	var head *sharedLink
	for i := 0; i < n; i++ {
		head = &sharedLink{Next: head, V: float64(i)}
	}
	return head
}

// Equal acyclic values shared on both sides are not cycles: k distinct
// chains of structs per side, paired every way beside mixed-key maps that
// send the comparison to its ordered walk, still compare equal and match.
func TestSharedAcyclicStructsBesideMixedKeyMapsMatch(t *testing.T) {
	var fill = func(n int, anyKeys bool) interface{} {
		if anyKeys {
			var m = map[interface{}]interface{}{}
			for i := 0; i < n; i++ {
				m[strconv.Itoa(i)] = "v"
			}
			return m
		}
		var m = map[string]interface{}{}
		for i := 0; i < n; i++ {
			m[strconv.Itoa(i)] = "v"
		}
		return m
	}
	// [A,C,C] against [B,B,D]: A,B interface{}-keyed, C,D string-keyed, all
	// too large to compare in place.
	var candidate = []interface{}{fill(80, true), fill(80, false), nil}
	candidate[2] = candidate[1]
	var needle = []interface{}{fill(80, true), nil, fill(80, false)}
	needle[1] = needle[0]
	const k = 12
	var lefts, rights [k]*sharedLink
	for i := range lefts {
		lefts[i], rights[i] = linkChain(2000), linkChain(2000)
	}
	for i := 0; i < k; i++ {
		for j := 0; j < k; j++ {
			candidate = append(candidate, lefts[i])
			needle = append(needle, rights[j])
		}
	}
	var evaluator = eval.Evaluator{}
	var deep = deepChain(directDepthPlus)
	assert(0, evaluator.Compare(reflect.ValueOf([]interface{}{deep, candidate}), reflect.ValueOf([]interface{}{deep, needle})), t)
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, 10*time.Second, func() {
			var vars = map[string]interface{}{"h": []interface{}{candidate}, "n": needle}
			if !jsonexpr.EvaluateBooleanExpr(membershipExpr(op), vars) {
				t.Errorf("%s: equal acyclic shared structs beside compatible mixed-key maps did not match", op)
			}
		})
	}
}

// A map pair compared in place keeps its key-type direction. Lists too
// large to compare in place, each ending in a small map, are paired so that
// the last pair is joined by transitivity: its maps, interface{} keys on the
// left against string keys on the right, cannot be looked up in that order,
// and the lists are unequal on the tracked path, as on the direct path and
// in v1.4.0.
func TestInPlaceMapPairsKeepTheirKeyDirection(t *testing.T) {
	var keyed = func(anyKeys bool, k int) interface{} {
		if anyKeys {
			var m = map[interface{}]interface{}{}
			for i := 0; i < k; i++ {
				m[strconv.Itoa(i)] = "v"
			}
			return m
		}
		var m = map[string]interface{}{}
		for i := 0; i < k; i++ {
			m[strconv.Itoa(i)] = "v"
		}
		return m
	}
	// Wrappers too large to compare in place, lists or objects of 70
	// numbers, each also holding one map of k keys: small maps (k=1, 5)
	// compared in place, larger ones (k=20, 80) tracked.
	var wrappers = map[string]func(m interface{}) interface{}{
		"list": func(m interface{}) interface{} {
			var l []interface{}
			for i := 0; i < 70; i++ {
				l = append(l, float64(i))
			}
			return append(l, m)
		},
		"object": func(m interface{}) interface{} {
			var o = map[string]interface{}{"m": m}
			for i := 0; i < 70; i++ {
				o["n"+strconv.Itoa(i)] = float64(i)
			}
			return o
		},
	}
	// An object compared in place holding two maps of different key types,
	// each of which clashes in a different pair.
	wrappers["object of two maps"] = func(m interface{}) interface{} {
		var o = map[string]interface{}{"m": m, "z": map[string]interface{}{"x": "v"}}
		if _, anyKeys := m.(map[interface{}]interface{}); anyKeys {
			o["z"] = map[interface{}]interface{}{"x": "v"}
		}
		var l []interface{}
		for i := 0; i < 70; i++ {
			l = append(l, float64(i))
		}
		return append(l, o)
	}
	var evaluator = eval.Evaluator{}
	var deep = deepChain(directDepthPlus)
	for name, wrap := range wrappers {
		for _, k := range []int{1, 5, 20, 80} {
			var x, y = wrap(keyed(false, k)), wrap(keyed(true, k))
			var p, q = wrap(keyed(true, k)), wrap(keyed(false, k))
			var lhs, rhs = []interface{}{x, y, x, y}, []interface{}{p, p, q, q}
			if got := evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)); got != nil {
				t.Errorf("%s wrappers, maps of %d keys, direct path: %v, want nil", name, k, got)
			}
			if got := evaluator.Compare(reflect.ValueOf([]interface{}{deep, lhs}), reflect.ValueOf([]interface{}{deep, rhs})); got != nil {
				t.Errorf("%s wrappers, maps of %d keys, tracked path: %v, want nil", name, k, got)
			}
			for _, op := range []string{"in", "contains"} {
				var vars = map[string]interface{}{"h": []interface{}{[]interface{}{deep, lhs}}, "n": []interface{}{deep, rhs}}
				if jsonexpr.EvaluateBooleanExpr(membershipExpr(op), vars) {
					t.Errorf("%s wrappers, maps of %d keys, %s: matched", name, k, op)
				}
			}
		}
	}
}

// Plain decoded objects compared in place beside one tracked pair of maps
// of different key types are walked again keeping each pair of maps for
// orientedEquals: a bounded cost of about 2 KB per object, paid only by a
// value that holds maps of different key types, as the CHANGELOG states.
func TestInPlaceObjectsBesideMixedKeyMapsStayCheap(t *testing.T) {
	var evaluator = eval.Evaluator{}
	var anyKeys = map[interface{}]interface{}{}
	var stringKeys = map[string]interface{}{}
	for i := 0; i < 80; i++ {
		anyKeys[strconv.Itoa(i)], stringKeys[strconv.Itoa(i)] = "v", "v"
	}
	var measure = func(n int) uint64 {
		var lhs, rhs = []interface{}{deepChain(directDepthPlus)}, []interface{}{deepChain(directDepthPlus)}
		for i := 0; i < n; i++ {
			lhs = append(lhs, map[string]interface{}{"a": float64(i), "b": "s"})
			rhs = append(rhs, map[string]interface{}{"a": float64(i), "b": "s"})
		}
		lhs, rhs = append(lhs, stringKeys), append(rhs, anyKeys)
		var least uint64
		for run := 0; run < 3; run++ {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			assert(0, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
			runtime.ReadMemStats(&after)
			if allocated := after.TotalAlloc - before.TotalAlloc; run == 0 || allocated < least {
				least = allocated
			}
		}
		return least
	}
	const n = 8192
	if perElement := int64(measure(n)-measure(n/4)) / (n - n/4); perElement > 4096 {
		t.Errorf("objects beside a mixed-key map pair: %d bytes per element", perElement)
	}
}

// Struct rings beside mixed-key maps scale linearly in the ordered walk: a
// ring of 100,000 against one of 100,001 matches in about the time of the
// first walk.
func TestMembershipLongStructRingsWithMixedKeyMapsAreLinear(t *testing.T) {
	var candidate, needle = mixedKeyCandidate(false)
	candidate = append(candidate, structRingValue(100000, "a"))
	needle = append(needle, structRingValue(100001, "a"))
	withinBound(t, "in", 10*time.Second, func() {
		assert(true, jsonexpr.EvaluateBooleanExpr(membershipExpr("in"), map[string]interface{}{"h": []interface{}{candidate}, "n": needle}), t)
	})
}

// Without maps of different key types, plain decoded objects on the tracked
// path keep no pair of maps and stay cheap.
func TestInPlaceObjectsWithoutMixedKeyMapsStayCheap(t *testing.T) {
	var evaluator = eval.Evaluator{}
	var measure = func(n int) uint64 {
		var lhs, rhs = []interface{}{deepChain(directDepthPlus)}, []interface{}{deepChain(directDepthPlus)}
		for i := 0; i < n; i++ {
			lhs = append(lhs, map[string]interface{}{"a": float64(i), "b": "s"})
			rhs = append(rhs, map[string]interface{}{"a": float64(i), "b": "s"})
		}
		var least uint64
		for run := 0; run < 3; run++ {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			assert(0, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
			runtime.ReadMemStats(&after)
			if allocated := after.TotalAlloc - before.TotalAlloc; run == 0 || allocated < least {
				least = allocated
			}
		}
		return least
	}
	const n = 8192
	if perElement := int64(measure(n)-measure(n/4)) / (n - n/4); perElement > 256 {
		t.Errorf("plain objects on the tracked path: %d bytes per element", perElement)
	}
}

// Empty maps of different key types compared in place are equal and carry
// no key direction. Beside cycles of lists too long for the ordered walk's
// bound, an empty interface{}-keyed map on the left against an empty
// string-keyed one on the right (the direction that fails when not empty)
// still matches, as in v1.4.0, which never looks up a key in an empty map.
func TestEmptyMixedKeyMapsInPlaceCarryNoDirection(t *testing.T) {
	var holder = func(empty interface{}) []interface{} {
		var l []interface{}
		for i := 0; i < 70; i++ {
			l = append(l, float64(i))
		}
		return append(l, map[string]interface{}{"e": empty})
	}
	// A string-keyed map on the right joined with an interface{}-keyed one
	// on the left elsewhere, so the empty pair's direction would be checked.
	var left = []interface{}{holder(map[interface{}]interface{}{}), map[string]interface{}{"tag": "beta"}, ringList(200)}
	var right = []interface{}{holder(map[string]interface{}{}), map[interface{}]interface{}{"tag": "beta"}, ringList(201)}
	for _, op := range []string{"in", "contains"} {
		var vars = map[string]interface{}{"h": []interface{}{left}, "n": right}
		if !jsonexpr.EvaluateBooleanExpr(membershipExpr(op), vars) {
			t.Errorf("%s: empty mixed-key maps compared in place, beside long rings, did not match", op)
		}
	}
}
