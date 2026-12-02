package jsonTest

import (
	"errors"
	"reflect"
	"testing"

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
