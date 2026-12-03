package jsonTest

import (
	"reflect"
	"runtime"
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

// A one-element array of a pointer to the interface holding it, compared with
// a slice holding itself: both are cycles, and neither side starts with a
// pointer on the other.
func TestCompareCyclicArrayWithCyclicSlice(t *testing.T) {
	var boxed interface{}
	boxed = [1]*interface{}{&boxed}
	var slice = []interface{}{nil}
	slice[0] = slice
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, 5*time.Second, func() {
			jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": []interface{}{boxed}, "n": slice})
			jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": []interface{}{slice}, "n": boxed})
		})
	}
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

// Equal values nested far deeper than the direct path's budget compare equal
// without growing the goroutine stack, as v1.4.0 did up to about 1.5 million
// levels.
func TestCompareVeryDeepValues(t *testing.T) {
	var nest = func(n int, leaf string) interface{} {
		var v interface{} = leaf
		for i := 0; i < n; i++ {
			v = []interface{}{v}
		}
		return v
	}
	var deep, other = nest(1000000, "x"), nest(1000000, "y")
	var evaluator = eval.Evaluator{}
	withinBound(t, "deep", 20*time.Second, func() {
		assert(0, evaluator.Compare(reflect.ValueOf(deep), reflect.ValueOf(nest(1000000, "x"))), t)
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
}

// Comparing maps whose key types differ is not symmetric, as in v1.4.0, and
// the tracked path does not use that to join pairs that were never compared.
func TestCompareMapsWithDifferentKeyTypesOnTheTrackedPath(t *testing.T) {
	var x = map[interface{}]interface{}{"k": 1.0}
	var y = map[string]interface{}{"k": 1.0}
	var lhs = []interface{}{x, y, y, x}
	var rhs = []interface{}{x, x, y, y}
	var pad = make([]interface{}, 20000)
	for i := range pad {
		pad[i] = float64(i)
	}
	var evaluator = eval.Evaluator{}
	var direct = evaluator.Compare(reflect.ValueOf(lhs), reflect.ValueOf(rhs))
	var tracked = evaluator.Compare(reflect.ValueOf(append(append([]interface{}(nil), pad...), lhs...)), reflect.ValueOf(append(append([]interface{}(nil), pad...), rhs...)))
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

// A value with shared parts compared with itself compares each part once.
func TestCompareSharedValueWithItself(t *testing.T) {
	var shared interface{} = "leaf"
	for i := 0; i < 40; i++ {
		shared = []interface{}{shared, shared}
	}
	var evaluator = eval.Evaluator{}
	withinBound(t, "self", time.Second, func() {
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
