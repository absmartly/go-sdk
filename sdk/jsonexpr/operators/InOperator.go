package operators

import (
	"encoding/json"
	"github.com/absmartly/go-sdk/sdk/jsonexpr/eval"
	"reflect"
	"strings"
)

type InOperator struct {
	BinaryOperator
}

func (v InOperator) Binary(evaluator eval.Evaluator, haystack interface{}, needle interface{}) interface{} {
	if _, isNumber := haystack.(json.Number); isNumber {
		// A json.Number is a number, not text to search, as a float64 is.
		return nil
	}
	var tp = reflect.ValueOf(haystack)
	if tp.Kind() == reflect.Array || tp.Kind() == reflect.Slice {
		for i := 0; i < tp.Len(); i++ {
			var result = evaluator.Compare(reflect.ValueOf(tp.Index(i).Interface()), reflect.ValueOf(needle))
			if result != nil && reflect.ValueOf(result).Int() == 0 {
				return true
			}
		}
		return false
	} else if tp.Kind() == reflect.String {
		var needleString, error = evaluator.StringConvert(reflect.ValueOf(needle))
		return error == nil && strings.Contains(tp.String(), needleString)
	} else if tp.Kind() == reflect.Map {
		// Only a map with string keys can hold the needle as a key; MapIndex
		// panics on a key of another type.
		var keyType = tp.Type().Key()
		if keyType.Kind() != reflect.String {
			return false
		}
		var needleString, error = evaluator.StringConvert(reflect.ValueOf(needle))
		return error == nil && tp.MapIndex(reflect.ValueOf(needleString).Convert(keyType)).IsValid()
	}
	return nil
}
