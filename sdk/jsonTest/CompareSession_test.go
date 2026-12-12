package jsonTest

import (
	"math"
	"reflect"
	"runtime"
	"runtime/debug"
	"testing"
	"time"

	"github.com/absmartly/go-sdk/sdk/jsonexpr"
	"github.com/absmartly/go-sdk/sdk/jsonexpr/eval"
)

// withinBound runs check and fails the test when it does not return in d.
func withinBound(t *testing.T, name string, d time.Duration, check func()) {
	t.Helper()
	var done = make(chan struct{})
	go func() {
		defer close(done)
		check()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not return within %v", name, d)
	}
}

func membershipExpr(op string) []interface{} {
	return []interface{}{map[string]interface{}{op: []interface{}{
		map[string]interface{}{"var": "h"},
		map[string]interface{}{"var": "n"},
	}}}
}

// A one-element array of a pointer to the interface holding it, against a
// slice holding itself: both are cycles, and neither side starts with a
// pointer on the other. v1.4.0 overflows the stack here. The comparison
// returns, and matches in both orders: a list and an array compare by
// elements and pointers and interfaces are followed, so every finite
// unrolling of the two is equal, as v1.4.0 finds for them.
func TestCompareCyclicArrayWithCyclicSliceReturnsAMatch(t *testing.T) {
	var boxed interface{}
	boxed = [1]*interface{}{&boxed}
	var slice = []interface{}{nil}
	slice[0] = slice
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, 5*time.Second, func() {
			assert(true, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": []interface{}{boxed}, "n": slice}), t)
			assert(true, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": []interface{}{slice}, "n": boxed}), t)
		})
	}
	// A finite unrolling of each, 50 levels deep, which v1.4.0 also finds
	// equal.
	var array, list interface{} = "x", "x"
	for i := 0; i < 50; i++ {
		var box = array
		array, list = [1]*interface{}{&box}, []interface{}{list}
	}
	assert(0, eval.Evaluator{}.Compare(reflect.ValueOf(array), reflect.ValueOf(list)), t)
}

// Two cyclic lists whose periods differ are compared in time close to linear
// in their size, not in the product of the periods.
func TestCompareCyclesOfDifferentPeriods(t *testing.T) {
	var cycle = func(n int) []interface{} {
		var nodes = make([][]interface{}, n)
		for i := range nodes {
			nodes[i] = []interface{}{nil}
		}
		for i := range nodes {
			nodes[i][0] = nodes[(i+1)%n]
		}
		return nodes[0]
	}
	for _, n := range []int{256, 1024, 4096} {
		var a, b = cycle(n), cycle(n + 1)
		withinBound(t, "cycles", time.Second, func() {
			assert(true, jsonexpr.EvaluateBooleanExpr(membershipExpr("contains"), map[string]interface{}{"h": []interface{}{a}, "n": b}), t)
		})
	}
}

// Equal values nested far deeper than the direct path goes compare equal on
// the tracked path, and unequal leaves are found there; v1.4.0 compared such
// values on the goroutine stack.
func TestCompareVeryDeepValues(t *testing.T) {
	var nest = func(n int, leaf string) interface{} {
		var v interface{} = leaf
		for i := 0; i < n; i++ {
			v = []interface{}{v}
		}
		return v
	}
	var deep, other = nest(300000, "x"), nest(300000, "y")
	var evaluator = eval.Evaluator{}
	withinBound(t, "deep", 20*time.Second, func() {
		assert(0, evaluator.Compare(reflect.ValueOf(deep), reflect.ValueOf(nest(300000, "x"))), t)
		assert(nil, evaluator.Compare(reflect.ValueOf(deep), reflect.ValueOf(other)), t)
	})
	runtime.GC()
}

// The direct path keeps ordinary comparisons allocation free well past the
// old 256-step threshold.
func TestCompareMediumCollectionsDoNotAllocate(t *testing.T) {
	var x = 1
	var flat = make([]interface{}, 600)
	var pointers = make([]interface{}, 600)
	var nested = make([]interface{}, 200)
	for i := range flat {
		flat[i] = float64(i)
		pointers[i] = &x
	}
	for i := range nested {
		nested[i] = []interface{}{float64(i)}
	}
	var evaluator = eval.Evaluator{}
	for _, data := range [][]interface{}{flat, pointers, nested} {
		var lhs, rhs = reflect.ValueOf(data), reflect.ValueOf(append([]interface{}(nil), data...))
		assert(0, evaluator.Compare(lhs, rhs), t)
		if allocs := testing.AllocsPerRun(20, func() { evaluator.Compare(lhs, rhs) }); allocs != 0 {
			t.Errorf("comparing %d elements allocated %v times", len(data), allocs)
		}
	}
	// A Go struct holding a long list of strings, compared in place. It is
	// in a list, as Compare's zero check on a struct itself allocates in
	// some Go versions' reflect.Value.IsZero.
	var tags = make([]string, 5000)
	for i := range tags {
		tags[i] = "t"
	}
	var lhs = reflect.ValueOf([]interface{}{struct{ Tags []string }{tags}})
	var rhs = reflect.ValueOf([]interface{}{struct{ Tags []string }{append([]string(nil), tags...)}})
	assert(0, evaluator.Compare(lhs, rhs), t)
	if allocs := testing.AllocsPerRun(20, func() { evaluator.Compare(lhs, rhs) }); allocs != 0 {
		t.Errorf("comparing a struct of %d strings allocated %v times", len(tags), allocs)
	}
	// A struct of 2,000 structs, none shared, stays on the direct path.
	type item struct {
		Name  string
		Score int
		Tags  []string
	}
	var order = func() interface{} {
		var items = make([]item, 2000)
		for i := range items {
			items[i] = item{Name: "n", Score: i, Tags: []string{"a", "b"}}
		}
		return struct {
			ID    string
			Items []item
		}{"o", items}
	}
	lhs, rhs = reflect.ValueOf([]interface{}{order()}), reflect.ValueOf([]interface{}{order()})
	assert(0, evaluator.Compare(lhs, rhs), t)
	if allocs := testing.AllocsPerRun(20, func() { evaluator.Compare(lhs, rhs) }); allocs != 0 {
		t.Errorf("comparing a struct of 2,000 structs allocated %v times", allocs)
	}
	// A struct of 40 pointers is compared without remembering them.
	var pointers40 = func() interface{} {
		var v = make([]*item, 40)
		for i := range v {
			v[i] = &item{Name: "n", Score: i}
		}
		return struct{ P []*item }{v}
	}
	lhs, rhs = reflect.ValueOf([]interface{}{pointers40()}), reflect.ValueOf([]interface{}{pointers40()})
	assert(0, evaluator.Compare(lhs, rhs), t)
	if allocs := testing.AllocsPerRun(20, func() { evaluator.Compare(lhs, rhs) }); allocs != 0 {
		t.Errorf("comparing a struct of 40 pointers allocated %v times", allocs)
	}
}

// Comparing maps whose key types differ is not symmetric, as in v1.4.0, and
// the tracked path does not use that to join pairs that were never compared.
func TestCompareMapsWithDifferentKeyTypesOnTheTrackedPath(t *testing.T) {
	var x = map[interface{}]interface{}{"k": 1.0}
	var y = map[string]interface{}{"k": 1.0}
	var lhs = []interface{}{x, y, y, x}
	var rhs = []interface{}{x, x, y, y}
	var evaluator = eval.Evaluator{}
	var direct = evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs))
	var tracked = evaluator.Compare(reflect.ValueOf(trackedDepth(lhs)), reflect.ValueOf(trackedDepth(rhs)))
	assert(nil, direct, t)
	assert(nil, tracked, t)
}

// One membership test resolves a pointer chain the list repeats once, and
// matches what comparing each element separately gives.
func TestMembershipResolvesSharedChainsOnce(t *testing.T) {
	const n = 16000
	var leaf = []interface{}{"x"}
	var chain = pointerChain(n, leaf)
	var haystack = make([]interface{}, n)
	for i := range haystack {
		haystack[i] = chain
	}
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, time.Second, func() {
			assert(true, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": haystack, "n": leaf}), t)
			assert(true, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": []interface{}{leaf}, "n": chain}), t)
			assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": haystack, "n": []interface{}{"y"}}), t)
		})
	}
}

// A value with shared parts compared with itself compares each part once
// after the direct path's fixed budget is spent: 2^40 paths, a bounded cost.
func TestCompareSharedValueWithItself(t *testing.T) {
	var shared interface{} = "leaf"
	for i := 0; i < 40; i++ {
		shared = []interface{}{shared, shared}
	}
	var evaluator = eval.Evaluator{}
	withinBound(t, "self", 5*time.Second, func() {
		assert(0, evaluator.Compare(reflect.ValueOf([]interface{}{shared}), reflect.ValueOf([]interface{}{shared})), t)
	})
}

// Many references to one long pointer chain resolve it once, also past the
// direct path's budget.
func TestCompareManyReferencesToOneChain(t *testing.T) {
	const n = 20000
	var leaf = []interface{}{"x"}
	var chain = pointerChain(n, leaf)
	var a, b = make([]interface{}, n), make([]interface{}, n)
	for i := range a {
		a[i], b[i] = chain, leaf
	}
	var evaluator = eval.Evaluator{}
	withinBound(t, "chains", 2*time.Second, func() {
		assert(0, evaluator.Compare(reflect.ValueOf(a), reflect.ValueOf(b)), t)
	})
}

// Cyclic maps whose key types differ, of periods n and n+1, compare in time
// close to linear: the check that their key types match is linear, and a
// cycle needs no second walk.
func TestCompareCyclicMapsWithDifferentKeyTypes(t *testing.T) {
	var stringCycle = func(n int) map[string]interface{} {
		var nodes = make([]map[string]interface{}, n)
		for i := range nodes {
			nodes[i] = map[string]interface{}{}
		}
		for i := range nodes {
			nodes[i]["next"] = nodes[(i+1)%n]
		}
		return nodes[0]
	}
	var anyCycle = func(n int) map[interface{}]interface{} {
		var nodes = make([]map[interface{}]interface{}, n)
		for i := range nodes {
			nodes[i] = map[interface{}]interface{}{}
		}
		for i := range nodes {
			nodes[i]["next"] = nodes[(i+1)%n]
		}
		return nodes[0]
	}
	for _, n := range []int{250, 4000} {
		var a, b = stringCycle(n), anyCycle(n + 1)
		for _, op := range []string{"in", "contains"} {
			withinBound(t, op, time.Second, func() {
				// A string-keyed map's keys are looked up in an interface{}-keyed
				// one, not the other way round, as in v1.4.0: a string-keyed
				// cycle in the haystack matches an interface{}-keyed needle, and
				// not the reverse.
				assert(true, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": []interface{}{a}, "n": b}), t)
				assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": []interface{}{b}, "n": a}), t)
			})
		}
	}
}

type pairOfArrays [2][1]interface{}

// The two elements of an array that has no address of its own are told apart
// by their places, past the direct path's budget.
func TestCompareElementsOfArraysWithoutAddress(t *testing.T) {
	var lhs = trackedDepth(pairOfArrays{{1.0}, {2.0}})
	var rhs = trackedDepth(pairOfArrays{{1.0}, {3.0}})
	var same = trackedDepth(pairOfArrays{{1.0}, {2.0}})
	var evaluator = eval.Evaluator{}
	assert(nil, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
	assert(0, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(same)), t)
}

// keyCycle is a cycle of n maps, each holding the next under "next"; the
// maps at the places anyAt picks have interface{} keys, the others string
// keys.
func keyCycle(n int, anyAt func(int) bool) interface{} {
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

// Cycles that mix key types so an interface{}-keyed map on the left meets a
// string-keyed one on the right are unequal, as v1.4.0 found when it
// returned, within the bounded pair walk that settles them.
func TestCompareCyclesWithClashingKeyTypes(t *testing.T) {
	var evaluator = eval.Evaluator{}
	for _, n := range []int{30, 2000} {
		var lhs = keyCycle(n, func(i int) bool { return i == 0 })
		var rhs = keyCycle(n+1, func(i int) bool { return i != 1 })
		withinBound(t, "clashing cycles", time.Second, func() {
			assert(nil, evaluator.Compare(reflect.ValueOf([]interface{}{lhs}), reflect.ValueOf([]interface{}{rhs})), t)
		})
	}
}

type namedList []interface{}

// The direct path hands deep values to the tracked path well before the
// goroutine stack grows: comparing lists nested 200,000 deep fits in an 8 MB
// stack, for lists of the type audience values decode to and for others.
func TestCompareDeepValuesInABoundedStack(t *testing.T) {
	var old = debug.SetMaxStack(8 << 20)
	defer debug.SetMaxStack(old)
	var evaluator = eval.Evaluator{}
	var plain = func() interface{} {
		var v interface{} = "x"
		for i := 0; i < 200000; i++ {
			v = []interface{}{v}
		}
		return v
	}
	var named = func() interface{} {
		var v interface{} = "x"
		for i := 0; i < 200000; i++ {
			v = namedList{v}
		}
		return v
	}
	assert(0, evaluator.Compare(reflect.ValueOf(plain()), reflect.ValueOf(plain())), t)
	assert(0, evaluator.Compare(reflect.ValueOf(named()), reflect.ValueOf(named())), t)
}

// A pointer chain longer than the direct path's budget still leads to the
// list it holds when Compare first asks whether each side is a list.
func TestCompareChainLongerThanTheBudget(t *testing.T) {
	var leaf = []interface{}{"x"}
	var chain = pointerChain(1<<21+10, leaf)
	var evaluator = eval.Evaluator{}
	assert(0, evaluator.Compare(reflect.ValueOf(leaf), reflect.ValueOf(chain)), t)
	assert(0, evaluator.Compare(reflect.ValueOf(chain), reflect.ValueOf(leaf)), t)
}

type node struct {
	Value float64
	Next  *node
}

// structCycle is a cycle of n structs linked by pointers.
func structCycle(n int) *node {
	var nodes = make([]*node, n)
	for i := range nodes {
		nodes[i] = &node{Value: 1}
	}
	for i := range nodes {
		nodes[i].Next = nodes[(i+1)%n]
	}
	return nodes[0]
}

// structChain is n structs linked by pointers, ending in nil.
func structChain(n int, last float64) *node {
	var head *node
	for i := 0; i < n; i++ {
		head = &node{Value: 1, Next: head}
	}
	head.Value = last
	return head
}

// Structs are compared as reflect.DeepEqual compares them, without
// recursing on the goroutine stack: struct cycles take time close to linear
// in their size, and a long struct chain fits in a bounded stack.
func TestCompareStructsWithCyclesAndDepth(t *testing.T) {
	for _, n := range []int{400, 4000} {
		var a, b = structCycle(n), structCycle(n + 1)
		for _, op := range []string{"in", "contains"} {
			withinBound(t, op, time.Second, func() {
				assert(true, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": []interface{}{a}, "n": b}), t)
			})
		}
	}
	var old = debug.SetMaxStack(8 << 20)
	defer debug.SetMaxStack(old)
	var evaluator = eval.Evaluator{}
	assert(0, evaluator.Compare(reflect.ValueOf(structChain(200000, 1)), reflect.ValueOf(structChain(200000, 1))), t)
	assert(nil, evaluator.Compare(reflect.ValueOf(structChain(200000, 1)), reflect.ValueOf(structChain(200000, 2))), t)
	assert(0, evaluator.Compare(reflect.ValueOf([]interface{}{structChain(200000, 1)}), reflect.ValueOf([]interface{}{structChain(200000, 1)})), t)
}

// A membership test whose list repeats one candidate many times finds the
// candidate unequal once past the direct path's budget, and remembers it:
// 8,000 repeats of an 8,000-element list of lists would otherwise be 6.4e7
// comparisons.
func TestMembershipRepeatsOfOneCandidate(t *testing.T) {
	const n = 8000
	var candidate, needle = make([]interface{}, n), make([]interface{}, n)
	for i := range candidate {
		candidate[i], needle[i] = []interface{}{float64(i)}, []interface{}{float64(i)}
	}
	needle[n-1] = []interface{}{-1.0}
	var haystack = make([]interface{}, n)
	for i := range haystack {
		haystack[i] = candidate
	}
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, 5*time.Second, func() {
			assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": haystack, "n": needle}), t)
		})
	}
}

// Flat lists longer than the direct path's budget compare on the tracked
// path without a stack entry per scalar element.
func TestCompareFlatListsPastTheBudget(t *testing.T) {
	const n = 3 << 20
	var lhs, rhs = make([]interface{}, n), make([]interface{}, n)
	for i := range lhs {
		lhs[i], rhs[i] = float64(i), float64(i)
	}
	var evaluator = eval.Evaluator{}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	assert(0, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
	runtime.ReadMemStats(&after)
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 1<<20 {
		t.Errorf("comparing two flat lists of %d elements allocated %d bytes", n, allocated)
	}
	rhs[n-1] = -1.0
	assert(nil, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
	rhs[n-1], rhs[n/2] = float64(n-1), -1.0
	assert(nil, evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
	rhs[n/2] = float64(n / 2)

	// A list of short lists of scalars, as audience values decode to, is
	// compared in place too.
	var nestedL, nestedR = make([]interface{}, n), make([]interface{}, n)
	for i := range nestedL {
		nestedL[i], nestedR[i] = []interface{}{float64(i), "x"}, []interface{}{float64(i), "x"}
	}
	runtime.GC()
	runtime.ReadMemStats(&before)
	assert(0, evaluator.Compare(reflect.ValueOf(nestedL), reflect.ValueOf(nestedR)), t)
	runtime.ReadMemStats(&after)
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 1<<20 {
		t.Errorf("comparing two lists of %d short lists allocated %d bytes", n, allocated)
	}
	nestedR[n/2] = []interface{}{float64(n / 2), "y"}
	assert(nil, evaluator.Compare(reflect.ValueOf(nestedL), reflect.ValueOf(nestedR)), t)
}

type pairStruct struct {
	First  float64
	second interface{}
}

type myInt int
type yourInt int
type myString string
type yourString string

type otherPair struct {
	First  float64
	second interface{}
}

// The strict comparison reflect.DeepEqual makes, on the tracked path, tells
// apart structs that differ in any field, exported or not, and values of
// different types.
func TestCompareStructsOnTheTrackedPath(t *testing.T) {
	var evaluator = eval.Evaluator{}
	var cases = []struct {
		lhs, rhs interface{}
		want     interface{}
	}{
		{pairStruct{1, "a"}, pairStruct{1, "a"}, 0},
		{pairStruct{1, "a"}, pairStruct{2, "a"}, nil},
		{pairStruct{1, "a"}, pairStruct{1, "b"}, nil},
		{pairStruct{1, []int{1}}, pairStruct{1, []int{2}}, nil},
		{pairStruct{1, "a"}, otherPair{1, "a"}, nil},
		{&pairStruct{1, "a"}, &pairStruct{1, "a"}, 0},
		{&pairStruct{1, "a"}, &pairStruct{1, "b"}, nil},
		{pairStruct{1, myInt(1)}, pairStruct{1, yourInt(1)}, nil},
		{&pairStruct{1, myInt(1)}, &pairStruct{1, yourInt(1)}, nil},
		{&pairStruct{1, "a"}, &otherPair{1, "a"}, nil},
		{[]interface{}{myString("x")}, []interface{}{yourString("x")}, nil},
		{[]interface{}{[]myString{"x"}}, []interface{}{[]yourString{"x"}}, nil},
	}
	for i, c := range cases {
		var got = evaluator.Compare(reflect.ValueOf(trackedDepth(c.lhs)), reflect.ValueOf(trackedDepth(c.rhs)))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
		if direct := evaluator.Compare(reflect.ValueOf([]interface{}{c.lhs}), reflect.ValueOf([]interface{}{c.rhs})); !reflect.DeepEqual(direct, c.want) {
			t.Errorf("case %d direct: %v, want %v", i, direct, c.want)
		}
	}
}

// Short lists of scalars inside a list, past the direct path: different
// lengths and a difference anywhere, also in a list longer than those
// compared in place, are found.
func TestCompareShortListsOnTheTrackedPath(t *testing.T) {
	var long = func(last float64) []interface{} {
		var l = make([]interface{}, 100)
		for i := range l {
			l[i] = float64(i)
		}
		l[99] = last
		return l
	}
	var cases = []struct {
		lhs, rhs []interface{}
		want     interface{}
	}{
		{[]interface{}{[]interface{}{1.0, 2.0}}, []interface{}{[]interface{}{1.0, 2.0}}, 0},
		{[]interface{}{[]interface{}{1.0, 2.0}}, []interface{}{[]interface{}{1.0}}, nil},
		{[]interface{}{[]interface{}{1.0}}, []interface{}{[]interface{}{1.0, 2.0}}, nil},
		{[]interface{}{[]interface{}{1.0, 2.0}}, []interface{}{[]interface{}{1.0, 3.0}}, nil},
		{[]interface{}{long(1)}, []interface{}{long(1)}, 0},
		{[]interface{}{long(1)}, []interface{}{long(2)}, nil},
	}
	var evaluator = eval.Evaluator{}
	for i, c := range cases {
		var got = evaluator.Compare(reflect.ValueOf(trackedDepth(c.lhs)), reflect.ValueOf(trackedDepth(c.rhs)))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
	// A list of long lists of scalars still pushes them, so the comparison
	// can find a difference in the last one after many equal ones.
	var many, other = make([]interface{}, 2000), make([]interface{}, 2000)
	for i := range many {
		many[i], other[i] = long(1), long(1)
	}
	other[1999] = long(2)
	assert(nil, evaluator.Compare(reflect.ValueOf(trackedDepth(many)), reflect.ValueOf(trackedDepth(other))), t)
}

// A long list of scalars is tracked, not compared in place, so a membership
// test that meets it many times remembers the difference it found.
func TestMembershipRepeatsOfALongScalarList(t *testing.T) {
	const n = 4000
	var candidate = make([]interface{}, n)
	for i := range candidate {
		candidate[i] = float64(i)
	}
	var needle = append([]interface{}(nil), candidate...)
	needle[n-1] = -1.0
	var haystack = make([]interface{}, 80000)
	for i := range haystack {
		haystack[i] = []interface{}{candidate}
	}
	withinBound(t, "repeats", 10*time.Second, func() {
		assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr("in"), map[string]interface{}{"h": haystack, "n": []interface{}{needle}}), t)
	})
}

type sharedPair struct{ A, B interface{} }
type hiddenPair struct{ a, b interface{} }
type hiddenMap struct{ m map[string]interface{} }
type hiddenPairs struct{ m map[string]hiddenPair }

// Structs and arrays held in interfaces have no address of their own: a
// value whose fields, exported or not, share one such part, n levels down,
// compares in time linear in n, not 2^n, also past the direct path.
func TestCompareSharedStructsAndArrays(t *testing.T) {
	var shapes = map[string]func(interface{}) interface{}{
		"struct":          func(v interface{}) interface{} { return sharedPair{A: v, B: v} },
		"array":           func(v interface{}) interface{} { return sharedPair{A: [2]interface{}{v, v}} },
		"unexported":      func(v interface{}) interface{} { return hiddenPair{a: v, b: v} },
		"unexportedArray": func(v interface{}) interface{} { return hiddenPair{a: [2]interface{}{v, v}} },
	}
	// Under a map in an unexported field, nothing below has an address or
	// can be read with Interface.
	var holders = map[string]func(interface{}) interface{}{
		"unexportedMap": func(v interface{}) interface{} { return hiddenMap{m: map[string]interface{}{"k": v}} },
		"mapInUnexportedField": func(v interface{}) interface{} {
			return hiddenPairs{m: map[string]hiddenPair{"k": {a: v, b: v}}}
		},
	}
	for _, name := range []string{"unexportedMap", "mapInUnexportedField"} {
		shapes[name] = func(v interface{}) interface{} { return hiddenPair{a: v, b: v} }
		shapes[name+"Array"] = func(v interface{}) interface{} { return hiddenPair{a: [2]interface{}{v, v}} }
		holders[name+"Array"] = holders[name]
	}
	var evaluator = eval.Evaluator{}
	for name, wrap := range shapes {
		var hold = holders[name]
		if hold == nil {
			hold = func(v interface{}) interface{} { return v }
		}
		var shared = func(n int) interface{} {
			var v interface{} = "leaf"
			for i := 0; i < n; i++ {
				v = wrap(v)
			}
			return hold(v)
		}
		for _, n := range []int{26, 40} {
			withinBound(t, name, time.Second, func() {
				assert(0, evaluator.Compare(reflect.ValueOf(shared(n)), reflect.ValueOf(shared(n))), t)
				assert(0, evaluator.Compare(reflect.ValueOf(trackedDepth(shared(n))), reflect.ValueOf(trackedDepth(shared(n)))), t)
			})
		}
	}
}

// A membership test whose list repeats one deep candidate remembers, past
// the direct path, that the candidate is unequal: 4,000 repeats of a
// 20,000-level candidate would otherwise be 8e7 steps.
func TestMembershipRepeatsOfOneDeepCandidate(t *testing.T) {
	var deep = func(leaf float64) interface{} {
		var v interface{} = leaf
		for i := 0; i < 20000; i++ {
			v = []interface{}{v}
		}
		return v
	}
	var candidate = deep(1)
	var haystack = make([]interface{}, 4000)
	for i := range haystack {
		haystack[i] = candidate
	}
	var needle = deep(2)
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, time.Second, func() {
			assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": haystack, "n": needle}), t)
		})
	}
}

type withFunc struct{ F func() }

// Like reflect.DeepEqual, structs holding the same non-nil func are unequal,
// and structs holding nil funcs are equal, on both paths.
func TestCompareStructsHoldingFuncs(t *testing.T) {
	var f = func() {}
	var evaluator = eval.Evaluator{}
	for _, c := range []struct {
		lhs, rhs interface{}
		want     interface{}
	}{
		{withFunc{f}, withFunc{f}, nil},
		{withFunc{}, withFunc{}, 0},
		{withFunc{f}, withFunc{}, nil},
	} {
		assert(c.want, evaluator.Compare(reflect.ValueOf([]interface{}{c.lhs}), reflect.ValueOf([]interface{}{c.rhs})), t)
		assert(c.want, evaluator.Compare(reflect.ValueOf(trackedDepth(c.lhs)), reflect.ValueOf(trackedDepth(c.rhs))), t)
	}
}

type geo struct{ Lat, Lng float64 }
type profile struct {
	Segments []string
	Geo      interface{}
}
type named struct{ Name string }
type holder struct{ V interface{} }

// Like reflect.DeepEqual, two interfaces holding the same struct are still
// compared: a NaN or a func is not equal to itself. Both before and after
// the direct path's budget.
func TestCompareSharedBoxesHoldingNaNOrFuncs(t *testing.T) {
	var nan interface{} = geo{math.NaN(), 1}
	var fn interface{} = withFunc{func() {}}
	for _, shared := range []interface{}{nan, fn} {
		for _, n := range []int{10, 2000} {
			var lhs, rhs = profile{make([]string, n), shared}, profile{make([]string, n), shared}
			assert(nil, eval.Evaluator{}.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)), t)
			assert(nil, eval.Evaluator{}.Compare(reflect.ValueOf(trackedDepth(lhs)), reflect.ValueOf(trackedDepth(rhs))), t)
			for _, op := range []string{"in", "contains"} {
				assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": []interface{}{lhs}, "n": rhs}), t)
			}
		}
	}
}

type link struct {
	Next interface{}
	N    float64
}

// A struct a membership test found unequal past the direct path is still
// unequal when the list holds it again, and is not compared again: 2,000
// holders of one 20,000-link chain would otherwise be 4e7 steps.
func TestMembershipRepeatsOfAnUnequalStruct(t *testing.T) {
	var shared interface{} = named{"x"}
	var haystack = []interface{}{trackedDepth(holder{shared}), trackedDepth(holder{shared})}
	for _, op := range []string{"in", "contains"} {
		assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": haystack, "n": trackedDepth(holder{named{"y"}})}), t)
		assert(true, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": haystack, "n": trackedDepth(holder{named{"x"}})}), t)
	}
	var chain = func(last float64) interface{} {
		var v interface{} = last
		for i := 0; i < 20000; i++ {
			v = link{Next: v}
		}
		return v
	}
	var candidate = chain(1)
	haystack = make([]interface{}, 2000)
	for i := range haystack {
		haystack[i] = holder{candidate}
	}
	var needle = holder{chain(2)}
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, time.Second, func() {
			assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": haystack, "n": needle}), t)
		})
	}
}

type typedLists struct {
	S []string
	F [3]float64
	I []int8
	B []bool
}

// Lists of one scalar type inside a struct are compared element by element
// as reflect.DeepEqual does: a difference anywhere, or a NaN, is unequal.
func TestCompareTypedScalarListsInStructs(t *testing.T) {
	var base = typedLists{S: []string{"a", "b"}, F: [3]float64{1, 2, 3}, I: []int8{1, 2}, B: []bool{true, false}}
	var copyOf = func(edit func(*typedLists)) typedLists {
		var v = typedLists{S: append([]string{}, base.S...), F: base.F, I: append([]int8{}, base.I...), B: append([]bool{}, base.B...)}
		if edit != nil {
			edit(&v)
		}
		return v
	}
	var evaluator = eval.Evaluator{}
	for i, c := range []struct {
		edit func(*typedLists)
		want interface{}
	}{
		{nil, 0},
		{func(v *typedLists) { v.S[1] = "c" }, nil},
		{func(v *typedLists) { v.F[2] = 4 }, nil},
		{func(v *typedLists) { v.F[0] = math.NaN() }, nil},
		{func(v *typedLists) { v.I[1] = 3 }, nil},
		{func(v *typedLists) { v.B[1] = true }, nil},
	} {
		var lhs, rhs = copyOf(c.edit), copyOf(c.edit)
		if c.want == nil {
			lhs = copyOf(nil)
		}
		if got := evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
	var nan = copyOf(func(v *typedLists) { v.F[0] = math.NaN() })
	assert(nil, evaluator.Compare(reflect.ValueOf(nan), reflect.ValueOf(nan)), t)
}

type sliceNode struct {
	L, R []sliceNode
	V    string
}

type mapNode struct {
	L, R map[string]mapNode
	V    string
}

type sharedNode struct {
	L, R *sharedNode
	V    interface{}
}

// A Go value whose levels reuse one part through two pointers or fields
// hands over from the direct path early, as reflect.DeepEqual remembers what
// it visits: 200 comparisons of a 30-level value take microseconds each, not
// the direct path's whole budget.
func TestCompareSharedGoValuesRepeatedly(t *testing.T) {
	var pointers = func() interface{} {
		var v = &sharedNode{V: "leaf"}
		for i := 0; i < 30; i++ {
			v = &sharedNode{L: v, R: v}
		}
		return v
	}
	var fields = func() interface{} {
		var v interface{} = "leaf"
		for i := 0; i < 30; i++ {
			v = sharedPair{A: v, B: v}
		}
		return v
	}
	var slices = func() interface{} {
		var v = sliceNode{V: "leaf"}
		for i := 0; i < 30; i++ {
			var s = []sliceNode{v}
			v = sliceNode{L: s, R: s}
		}
		return v
	}
	var maps = func() interface{} {
		var v = mapNode{V: "leaf"}
		for i := 0; i < 30; i++ {
			var m = map[string]mapNode{"k": v}
			v = mapNode{L: m, R: m}
		}
		return v
	}
	// Below a map in an unexported field, nothing has an identity: the
	// tracked path takes over.
	var hidden = func() interface{} {
		var v interface{} = "leaf"
		for i := 0; i < 30; i++ {
			v = hiddenPair{a: [2]interface{}{v, v}}
		}
		return hiddenMap{m: map[string]interface{}{"k": v}}
	}
	var evaluator = eval.Evaluator{}
	for name, build := range map[string]func() interface{}{"pointers": pointers, "fields": fields, "slices": slices, "maps": maps, "hidden": hidden} {
		for _, inList := range []bool{false, true} {
			var l, r = build(), build()
			if inList {
				l, r = []interface{}{"x", l}, []interface{}{"x", r}
			}
			var lhs, rhs = reflect.ValueOf(l), reflect.ValueOf(r)
			withinBound(t, name, time.Second, func() {
				for i := 0; i < 200; i++ {
					assert(0, evaluator.Compare(lhs, rhs), t)
				}
			})
		}
	}
}

type bigPair struct{ A, B int }

type remembered struct {
	Pad    []*int
	A, B   []*int
	hidden [2]interface{}
}

// Once the direct path remembers pairs, it tells apart slices that share a
// backing array but differ in length, and values without an address of
// their own, as reflect.DeepEqual does.
func TestCompareRememberedPairsKeepTheirLengthAndIdentity(t *testing.T) {
	var build = func(last int, hidden int) remembered {
		var v = remembered{Pad: make([]*int, 80)}
		for i := range v.Pad {
			v.Pad[i] = new(int)
		}
		var p = make([]*int, 100)
		for i := range p {
			p[i] = new(int)
		}
		*p[99] = last
		v.A, v.B = p[:99], p
		v.hidden = [2]interface{}{bigPair{1, 1}, bigPair{2, hidden}}
		return v
	}
	var evaluator = eval.Evaluator{}
	var compare = func(lhs, rhs remembered) interface{} {
		return evaluator.Compare(reflect.ValueOf([]interface{}{lhs}), reflect.ValueOf([]interface{}{rhs}))
	}
	assert(0, compare(build(1, 2), build(1, 2)), t)
	assert(nil, compare(build(1, 2), build(1, 3)), t)
	// Without the unexported boxes, which have no address and hand the
	// comparison to the tracked path, the slices are compared directly.
	var direct = func(last int) remembered {
		var v = build(last, 2)
		v.hidden = [2]interface{}{}
		return v
	}
	assert(0, compare(direct(1), direct(1)), t)
	assert(nil, compare(direct(1), direct(2)), t)
}

type smallBox struct{ ID int }

type withOptional struct {
	Items    []*int
	Manager  *int
	Children []interface{}
}

// Boxed values no larger than a pointer and nil pointers are compared
// without being remembered, so they keep the direct path past its first
// 64 remembered pairs and allocate nothing.
func TestCompareSmallBoxesAndNilPointersStayDirect(t *testing.T) {
	var build = func(manager *int) interface{} {
		var v = withOptional{Items: make([]*int, 100), Manager: manager, Children: make([]interface{}, 1000)}
		for i := range v.Items {
			v.Items[i] = new(int)
		}
		for i := range v.Children {
			v.Children[i] = smallBox{i}
		}
		return []interface{}{v}
	}
	var evaluator = eval.Evaluator{}
	var lhs, rhs = reflect.ValueOf(build(nil)), reflect.ValueOf(build(nil))
	assert(0, evaluator.Compare(lhs, rhs), t)
	assert(nil, evaluator.Compare(lhs, reflect.ValueOf(build(new(int)))), t)
	if allocs := testing.AllocsPerRun(20, func() { evaluator.Compare(lhs, rhs) }); allocs > 20 {
		t.Errorf("comparing small boxes past the remembered pairs allocated %v times", allocs)
	}
	var other = reflect.ValueOf(build(new(int)))
	if allocs := testing.AllocsPerRun(20, func() { evaluator.Compare(lhs, other) }); allocs > 20 {
		t.Errorf("comparing a nil pointer past the remembered pairs allocated %v times", allocs)
	}
	assert(nil, evaluator.Compare(other, lhs), t)
	if allocs := testing.AllocsPerRun(20, func() { evaluator.Compare(other, lhs) }); allocs > 20 {
		t.Errorf("comparing with a nil pointer past the remembered pairs allocated %v times", allocs)
	}
}

// Arrays shared at alternating boxing levels (an array in an interface, an
// array inside an array) match through contains in time linear in their
// levels.
func TestMembershipSharedArraysAtAlternatingBoxingLevels(t *testing.T) {
	var box = func(x interface{}) [2]interface{} { return [2]interface{}{x, x} }
	var pair = func(x interface{}) interface{} { return [2][2]interface{}{box(x), box(x)} }
	var haystack, needle interface{} = "leaf", box("leaf")
	for i := 0; i < 40; i++ {
		haystack, needle = pair(haystack), pair(needle)
	}
	haystack = box(haystack)
	withinBound(t, "contains", 5*time.Second, func() {
		assert(true, jsonexpr.EvaluateBooleanExpr(membershipExpr("contains"), map[string]interface{}{"h": []interface{}{haystack}, "n": needle}), t)
	})
}
