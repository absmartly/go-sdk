package operators

import (
	"encoding/json"
	"github.com/absmartly/go-sdk/sdk/jsonexpr/eval"
	"reflect"
	"strings"
)

var stringType = reflect.TypeOf("")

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
		// Only a map whose keys can hold a string can hold the needle as a
		// key; MapIndex panics on a key of another type.
		var keyType = tp.Type().Key()
		if keyType != stringType && keyType.Kind() != reflect.String && !stringType.AssignableTo(keyType) {
			return false
		}
		var needleString, error = evaluator.StringConvert(reflect.ValueOf(needle))
		if error != nil {
			return false
		}
		var key = reflect.ValueOf(needleString)
		if keyType != stringType && keyType.Kind() == reflect.String {
			key = key.Convert(keyType)
		}
		return tp.MapIndex(key).IsValid()
	}
	return nil
}
