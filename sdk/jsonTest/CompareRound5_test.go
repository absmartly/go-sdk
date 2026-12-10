package jsonTest

import (
	"fmt"
	"reflect"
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

// An unrelated cycle does not stop compatible map pairs from matching.
func TestMembershipMixedKeyMapsWithACycle(t *testing.T) {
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
// returns; eval's TestOrderedComparisonsShareOneBudget pins the bound.
func TestMembershipManyClashingCyclesIsBounded(t *testing.T) {
	var needle = keyCycle(301, func(i int) bool { return i != 1 })
	var haystack = make([]interface{}, 200)
	for i := range haystack {
		haystack[i] = keyCycle(300, func(i int) bool { return i == 0 })
	}
	for _, op := range []string{"in", "contains"} {
		withinBound(t, op, 10*time.Second, func() {
			assert(false, jsonexpr.EvaluateBooleanExpr(membershipExpr(op), map[string]interface{}{"h": haystack, "n": needle}), t)
		})
	}
}
