package jsonTest

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/absmartly/go-sdk/sdk/jsonexpr"
	"github.com/absmartly/go-sdk/sdk/jsonexpr/eval"
)

type groupKey string

func TestExtractVarMapKeyTypes(t *testing.T) {
	var vars = map[string]interface{}{
		"ints":    map[int][]string{1: {"beta"}},
		"errs":    map[error]int{errors.New("beta"): 1},
		"named":   map[groupKey]string{"beta": "yes"},
		"ifaces":  map[interface{}]interface{}{"beta": "yes"},
		"strings": map[string]string{"beta": "yes"},
	}
	var evaluator = eval.Evaluator{Vars: vars}
	assert(nil, evaluator.ExtractVar("ints/1"), t)
	assert(nil, evaluator.ExtractVar("errs/beta"), t)
	assert("yes", evaluator.ExtractVar("named/beta"), t)
	assert("yes", evaluator.ExtractVar("ifaces/beta"), t)
	assert("yes", evaluator.ExtractVar("strings/beta"), t)
	assert(nil, evaluator.ExtractVar("strings/Beta"), t)
}

// Decoded JSON maps are read directly, with v1.4.0's results: zero values
// are kept, a nil value or a missing key has none.
func TestExtractVarFromDecodedJSONMaps(t *testing.T) {
	var nilMap map[string]interface{}
	var vars = map[string]interface{}{
		"zero": 0.0, "empty": "", "no": false, "null": nil, "nilMap": nilMap,
		"m": map[string]interface{}{"a": 0.0, "b": nil, "c": map[string]interface{}{}},
	}
	var evaluator = eval.Evaluator{Vars: vars}
	assert(0.0, evaluator.ExtractVar("zero"), t)
	assert("", evaluator.ExtractVar("empty"), t)
	assert(false, evaluator.ExtractVar("no"), t)
	assert(nil, evaluator.ExtractVar("null"), t)
	assert(nilMap, evaluator.ExtractVar("nilMap"), t)
	assert(nil, evaluator.ExtractVar("nilMap/x"), t)
	assert(0.0, evaluator.ExtractVar("m/a"), t)
	assert(nil, evaluator.ExtractVar("m/b"), t)
	assert(map[string]interface{}{}, evaluator.ExtractVar("m/c"), t)
	assert(nil, evaluator.ExtractVar("m/c/x"), t)
	assert(nil, evaluator.ExtractVar("missing"), t)
	assert(nil, evaluator.ExtractVar("zero/x"), t)
}

func TestExtractVarListIndexBounds(t *testing.T) {
	var evaluator = eval.Evaluator{Vars: map[string]interface{}{"groups": []string{"beta", "gamma"}}}
	assert("beta", evaluator.ExtractVar("groups/0"), t)
	assert("gamma", evaluator.ExtractVar("groups/1"), t)
	assert(nil, evaluator.ExtractVar("groups/2"), t)
	assert(nil, evaluator.ExtractVar("groups/-1"), t)
}

func TestNullArgumentsAndVarsEvaluateWithoutPanic(t *testing.T) {
	for _, op := range []string{"in", "contains", "eq", "match", "and", "or"} {
		assert(nil, eval.Evaluator{Operators: jsonexpr.Operators}.Evaluate(reflect.ValueOf(map[string]interface{}{op: nil})), t)
	}
	var expr = []interface{}{map[string]interface{}{"contains": []interface{}{map[string]interface{}{"var": "tags"}, map[string]interface{}{"value": "beta"}}}}
	assert(false, jsonexpr.EvaluateBooleanExpr(expr, nil), t)
}

func TestDeepJSONAudienceValuesStillCompareEqual(t *testing.T) {
	var deep interface{} = "x"
	for i := 0; i < 70; i++ {
		deep = []interface{}{deep}
	}
	for _, op := range []string{"eq", "in", "contains"} {
		var haystack interface{} = deep
		if op != "eq" {
			haystack = []interface{}{deep}
		}
		var expr = []interface{}{map[string]interface{}{op: []interface{}{map[string]interface{}{"value": haystack}, map[string]interface{}{"value": deep}}}}
		assert(true, jsonexpr.EvaluateBooleanExpr(expr, nil), t)
	}
}

// Two slices sharing a backing array but differing in length are separate
// comparisons: an equal prefix does not make the longer slices equal.
func TestDeepEqualsComparesSharedArraysByLength(t *testing.T) {
	var a = []interface{}{1, 2, 3}
	var b = []interface{}{1, 2, 4}
	var expr = []interface{}{map[string]interface{}{"eq": []interface{}{map[string]interface{}{"var": "h"}, map[string]interface{}{"var": "n"}}}}
	var nest = func(v interface{}) interface{} {
		return trackedDepth(v)
	}
	assert(false, jsonexpr.EvaluateBooleanExpr(expr, map[string]interface{}{"h": nest([]interface{}{a[:2], a}), "n": nest([]interface{}{b[:2], b})}), t)
	assert(true, jsonexpr.EvaluateBooleanExpr(expr, map[string]interface{}{"h": nest([]interface{}{a[:2], a[:2]}), "n": nest([]interface{}{b[:2], b[:2]})}), t)
}

// Comparing a wide list of shallow lists allocates no more than the
// comparison's own values do.
func TestShallowListComparisonDoesNotAllocate(t *testing.T) {
	var haystack = make([]interface{}, 0, 40)
	for i := 0; i < 40; i++ {
		haystack = append(haystack, []interface{}{"a", float64(i)})
	}
	var evaluator = eval.Evaluator{}
	var lhs, rhs = reflect.ValueOf(haystack), reflect.ValueOf(append([]interface{}(nil), haystack...))
	var allocs = testing.AllocsPerRun(20, func() { evaluator.Compare(lhs, rhs) })
	if allocs > 0 {
		t.Errorf("comparing shallow lists allocated %v times", allocs)
	}
}

// Arrays held by value are compared element by element even when they are
// boxed apart, deep enough that the comparison tracks them.
func TestDeepEqualsBoxedArrays(t *testing.T) {
	var nest = func(v interface{}) interface{} {
		return trackedDepth(v)
	}
	var expr = []interface{}{map[string]interface{}{"eq": []interface{}{map[string]interface{}{"var": "h"}, map[string]interface{}{"var": "n"}}}}
	var cases = []struct {
		h, n interface{}
		want bool
	}{
		{[2]interface{}{"a", "b"}, [2]interface{}{"a", "b"}, true},
		{[2]interface{}{"a", "b"}, [2]interface{}{"a", "c"}, false},
		{[]interface{}{[2]interface{}{"a", "b"}, [2]interface{}{"a", "b"}}, []interface{}{[2]interface{}{"a", "b"}, [2]interface{}{"a", "c"}}, false},
		{[0]interface{}{}, [0]interface{}{}, true},
		{[]interface{}{[0]int{}, [1]int{1}}, []interface{}{[0]int{}, [1]int{2}}, false},
	}
	for i, c := range cases {
		assert(c.want, jsonexpr.EvaluateBooleanExpr(expr, map[string]interface{}{"h": nest(c.h), "n": nest(c.n)}), t)
		if t.Failed() {
			t.Fatalf("case %d", i)
		}
	}
}

// pointerChain is value behind n pointers to interfaces.
func pointerChain(n int, value interface{}) interface{} {
	for i := 0; i < n; i++ {
		var held = value
		value = &held
	}
	return value
}

// A pointer chain longer than the depth from which unwrap checks for loops
// resolves to its value.
func TestDeepEqualsLongPointerChains(t *testing.T) {
	var expr = []interface{}{map[string]interface{}{"eq": []interface{}{map[string]interface{}{"var": "h"}, map[string]interface{}{"var": "n"}}}}
	var cases = []struct {
		h, n interface{}
		want bool
	}{
		{[]interface{}{pointerChain(100, "x")}, []interface{}{nil}, false},
		{[]interface{}{pointerChain(100, "x")}, []interface{}{pointerChain(100, "y")}, false},
		{[]interface{}{pointerChain(100, "x")}, []interface{}{pointerChain(100, "x")}, true},
		{[]interface{}{pointerChain(100, "x")}, []interface{}{"x"}, true},
	}
	for i, c := range cases {
		if got := jsonexpr.EvaluateBooleanExpr(expr, map[string]interface{}{"h": c.h, "n": c.n}); got != c.want {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
}

type selfLoop *selfLoop

// A pointer to itself is not nil.
func TestDeepEqualsSelfPointerIsNotNil(t *testing.T) {
	var loop selfLoop
	loop = &loop
	var expr = []interface{}{map[string]interface{}{"eq": []interface{}{map[string]interface{}{"var": "h"}, map[string]interface{}{"var": "n"}}}}
	assert(false, jsonexpr.EvaluateBooleanExpr(expr, map[string]interface{}{"h": []interface{}{loop}, "n": []interface{}{nil}}), t)
	assert(true, jsonexpr.EvaluateBooleanExpr(expr, map[string]interface{}{"h": []interface{}{loop}, "n": []interface{}{loop}}), t)
}

// Elements of one array are tracked at their own places: the second
// element of an array is not taken for its first.
func TestDeepEqualsArrayElementsAreDistinct(t *testing.T) {
	var nest = func(v interface{}) interface{} {
		return trackedDepth(v)
	}
	var lhs = &[2][3]interface{}{{"a", "b", "c"}, {"a", "b", "c"}}
	var rhs = &[2][3]interface{}{{"a", "b", "c"}, {"a", "b", "d"}}
	var expr = []interface{}{map[string]interface{}{"eq": []interface{}{map[string]interface{}{"var": "h"}, map[string]interface{}{"var": "n"}}}}
	assert(false, jsonexpr.EvaluateBooleanExpr(expr, map[string]interface{}{"h": nest(*lhs), "n": nest(*rhs)}), t)
	var same = [2][3]interface{}{{"a", "b", "c"}, {"a", "b", "c"}}
	assert(true, jsonexpr.EvaluateBooleanExpr(expr, map[string]interface{}{"h": nest(same), "n": nest(*lhs)}), t)
}

func TestSharedPointerChainsResolveOncePerComparison(t *testing.T) {
	const n = 16000
	for _, leaf := range []interface{}{[]interface{}{"x"}, [2]interface{}{"x", "y"}, [8]byte{1}} {
		var links = make([]interface{}, n+1)
		links[0] = leaf
		for i := 1; i <= n; i++ {
			var held = links[i-1]
			links[i] = &held
		}
		for _, differentLinks := range []bool{false, true} {
			var a, b = make([]interface{}, n), make([]interface{}, n)
			for i := range a {
				a[i], b[i] = links[n], leaf
				if differentLinks {
					a[i] = links[i+1]
				}
			}
			var evaluator = eval.Evaluator{}
			var lhs, rhs = reflect.ValueOf(a), reflect.ValueOf(b)
			var start = time.Now()
			assert(0, evaluator.Compare(lhs, rhs), t)
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Errorf("%T shared chain comparison with different links=%v took %v", leaf, differentLinks, elapsed)
			}
			// Each distinct starting link resolves once; quadratic work would be
			// about n*n/2 steps.
			if allocs := testing.AllocsPerRun(1, func() { evaluator.Compare(lhs, rhs) }); allocs > 4*n {
				t.Errorf("%T shared chain comparison with different links=%v allocated %v times", leaf, differentLinks, allocs)
			}
		}
	}
}

func TestSmallCollectionComparisonDoesNotAllocate(t *testing.T) {
	x := 1
	for _, data := range [][]interface{}{{1, "x", true, 3.0}, {&x, &x, &x, &x}} {
		lhs, rhs := reflect.ValueOf(data), reflect.ValueOf(append([]interface{}(nil), data...))
		evaluator := eval.Evaluator{}
		assert(0, evaluator.Compare(lhs, rhs), t)
		if allocs := testing.AllocsPerRun(20, func() { evaluator.Compare(lhs, rhs) }); allocs != 0 {
			t.Errorf("small collection comparison allocated %v times", allocs)
		}
	}
}

// trackedDepth is v nested in single-element lists deep enough that a
// comparison of it continues on the tracked path.
func trackedDepth(v interface{}) interface{} {
	for i := 0; i < 5000; i++ {
		v = []interface{}{v}
	}
	return v
}
