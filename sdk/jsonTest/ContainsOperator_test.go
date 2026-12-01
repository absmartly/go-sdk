package jsonTest

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/absmartly/go-sdk/sdk/jsonexpr"
	"github.com/absmartly/go-sdk/sdk/jsonexpr/eval"
)

// inCase is one `in` evaluation, with want the result of `in`.
type inCase struct {
	name     string
	haystack interface{}
	needle   interface{}
	want     interface{}
}

// inCases are the existing `in` cases (InOperator_test.go, the json.Number
// cases of Evaluator_test.go and the audience cases), plus null operands.
var inCases = []inCase{
	{"string prefix", "abcsfbd", "abc", true},
	{"string middle", "abcdefghijk", "def", true},
	{"string missing", "abcdefghijk", "xxx", false},
	{"language en", "en-US", "en", true},
	{"language fr", "en-US", "fr", false},
	{"string number needle", "prefix0.0000001suffix", json.Number("1e-7"), true},
	{"string raw number spelling", "prefix1e-7suffix", json.Number("1e-7"), false},
	{"string big number needle", "a12345678901234568b", json.Number("12345678901234567"), true},
	{"empty array int", []interface{}{}, 1, false},
	{"empty array string", []interface{}{}, "1", false},
	{"empty array false", []interface{}{}, false, false},
	{"empty array true", []interface{}{}, true, false},
	{"array missing 2", []interface{}{0, 1}, 2, false},
	{"array missing 3", []interface{}{0, 1}, 3, false},
	{"array has 1", []interface{}{1, 2}, 1, true},
	{"array has 2", []interface{}{1, 2}, 2, true},
	{"array compares across types", []interface{}{"1", "2"}, 2, true},
	{"map missing c", map[string]interface{}{"a": 1, "b": 2}, "c", false},
	{"map missing a", map[string]interface{}{"b": 3, "c": 3, "0": 100}, "a", false},
	{"map has b", map[string]interface{}{"b": 3, "c": 3, "0": 100}, "b", true},
	{"map has c", map[string]interface{}{"b": 3, "c": 3, "0": 100}, "c", true},
	{"map has numeric key", map[string]interface{}{"b": 3, "c": 3, "0": 100}, 0, true},
	{"json.Number haystack", json.Number("123"), "2", nil},
	{"float haystack", float64(123), "2", nil},
	{"bool haystack", true, "t", nil},
	{"string haystack 123", "123", "2", true},
	{"null haystack", nil, "abc", nil},
	{"null needle", "abcdefghijk", nil, nil},
	{"null both", nil, nil, nil},
}

func evaluateBinary(op string, haystack interface{}, needle interface{}) interface{} {
	var evaluator = eval.Evaluator{Operators: jsonexpr.Operators, Vars: map[string]interface{}{"haystack": haystack, "needle": needle}}
	var expr = map[string]interface{}{op: []interface{}{
		map[string]interface{}{"var": "haystack"},
		map[string]interface{}{"var": "needle"},
	}}
	return evaluator.Evaluate(reflect.ValueOf(expr))
}

func TestContainsIsAnAliasOfIn(t *testing.T) {
	for _, c := range inCases {
		var in = evaluateBinary("in", c.haystack, c.needle)
		var contains = evaluateBinary("contains", c.haystack, c.needle)
		if !reflect.DeepEqual(in, c.want) {
			t.Errorf("%s: in(%#v, %#v) = %#v, want %#v", c.name, c.haystack, c.needle, in, c.want)
		}
		if !reflect.DeepEqual(contains, in) {
			t.Errorf("%s: contains(%#v, %#v) = %#v, in gives %#v", c.name, c.haystack, c.needle, contains, in)
		}
	}
	if !reflect.DeepEqual(jsonexpr.Operators["contains"], jsonexpr.Operators["in"]) {
		t.Error("contains is not registered as the in operator")
	}
}

// Audiences use contains the way they use in, through EvaluateBooleanExpr.
func TestContainsInBooleanExpressions(t *testing.T) {
	for _, op := range []string{"in", "contains"} {
		var langEn = []interface{}{map[string]interface{}{op: []interface{}{
			map[string]interface{}{"var": map[string]interface{}{"path": "language"}},
			map[string]interface{}{"value": "en"},
		}}}
		assert(true, jsonexpr.EvaluateBooleanExpr(langEn, john), t)
		assert(true, jsonexpr.EvaluateBooleanExpr(langEn, terry), t)
		assert(false, jsonexpr.EvaluateBooleanExpr(langEn, kate), t)
		assert(false, jsonexpr.EvaluateBooleanExpr(langEn, maria), t)
		assert(false, jsonexpr.EvaluateBooleanExpr(langEn, map[string]interface{}{}), t)
	}
}

// A map whose keys are not strings never holds the needle as a key.
func TestMembershipOnIncompatibleMapKeys(t *testing.T) {
	for _, op := range []string{"in", "contains"} {
		assert(false, evaluateBinary(op, map[int]string{1: "beta"}, "beta"), t)
		assert(false, evaluateBinary(op, map[int]string{1: "beta"}, 1), t)
		assert(true, evaluateBinary(op, map[string]int{"1": 2}, 1), t)
	}
}

type tagKey string

// A map keyed by a named string type looks the needle up as that type.
func TestMembershipOnNamedStringMapKeys(t *testing.T) {
	for _, op := range []string{"in", "contains"} {
		assert(true, evaluateBinary(op, map[tagKey]int{"beta": 1}, "beta"), t)
		assert(false, evaluateBinary(op, map[tagKey]int{"beta": 1}, "alpha"), t)
	}
}

// A map with interface keys, as yaml.v2 decodes, is searched by string key.
func TestMembershipOnInterfaceMapKeys(t *testing.T) {
	for _, op := range []string{"in", "contains"} {
		assert(true, evaluateBinary(op, map[interface{}]interface{}{"beta": 1}, "beta"), t)
		assert(false, evaluateBinary(op, map[interface{}]interface{}{"beta": 1}, "alpha"), t)
		assert(false, evaluateBinary(op, map[interface{}]interface{}{1: "beta"}, "beta"), t)
	}
}

// A needle with no string form is never a key, and a map keyed by an
// interface a string does not implement never holds one.
func TestMembershipOnMapsWithUnusableNeedlesOrKeys(t *testing.T) {
	for _, op := range []string{"in", "contains"} {
		assert(false, evaluateBinary(op, map[string]int{"beta": 1}, []interface{}{"beta"}), t)
		assert(false, evaluateBinary(op, map[interface{}]interface{}{"beta": 1}, map[string]interface{}{}), t)
		assert(false, evaluateBinary(op, map[error]int{errors.New("beta"): 1}, "beta"), t)
		assert(false, evaluateBinary(op, map[string]int{"": 1}, []interface{}{"x"}), t)
		assert(false, evaluateBinary(op, map[string]int{"beta": 1}, "Beta"), t)
	}
}
