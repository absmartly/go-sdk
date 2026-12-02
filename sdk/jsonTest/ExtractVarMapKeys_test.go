package jsonTest

import (
	"errors"
	"testing"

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
