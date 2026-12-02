package sdk

import (
	"fmt"
	"testing"
	"time"
)

func TestAudienceMatcher_EvaluateNullOnEmpty(t *testing.T) {
	var matcher = AudienceMatcher{
		Deserializer_: DefaultAudienceDeserializer{},
	}
	var res, err = matcher.Evaluate("", nil)
	assertAny(Result{}, res, t)
	assertAny("can't evaluate data", err.Error(), t)

	res, err = matcher.Evaluate("{}", nil)
	assertAny(Result{}, res, t)
	assertAny("can't evaluate data", err.Error(), t)

	res, err = matcher.Evaluate("null", nil)
	assertAny(Result{}, res, t)
	assertAny("can't evaluate data", err.Error(), t)
}

func TestAudienceMatcher_EvaluateNullIfFilterNotMapOrList(t *testing.T) {
	var matcher = AudienceMatcher{
		Deserializer_: DefaultAudienceDeserializer{},
	}
	var res, err = matcher.Evaluate("{\"filter\":null}", nil)
	assertAny(Result{}, res, t)
	assertAny("can't evaluate data", err.Error(), t)

	res, err = matcher.Evaluate("{\"filter\":false}", nil)
	assertAny(Result{}, res, t)
	assertAny("can't evaluate data", err.Error(), t)

	res, err = matcher.Evaluate("{\"filter\":5}", nil)
	assertAny(Result{}, res, t)
	assertAny("can't evaluate data", err.Error(), t)

	res, err = matcher.Evaluate("{\"filter\":\"a\"}", nil)
	assertAny(Result{}, res, t)
	assertAny("can't evaluate data", err.Error(), t)
}

func TestAudienceMatcher_EvaluateNReturnsBoolean(t *testing.T) {
	var matcher = AudienceMatcher{
		Deserializer_: DefaultAudienceDeserializer{},
	}
	var res, err = matcher.Evaluate("{\"filter\":[{\"value\":5}]}", nil)
	assertAny(true, res.Get(), t)
	assertAny(nil, err, t)

	res, err = matcher.Evaluate("{\"filter\":[{\"value\":true}]}", nil)
	assertAny(true, res.Get(), t)
	assertAny(nil, err, t)

	res, err = matcher.Evaluate("{\"filter\":[{\"value\":1}]}", nil)
	assertAny(true, res.Get(), t)
	assertAny(nil, err, t)

	res, err = matcher.Evaluate("{\"filter\":[{\"value\":null}]}", nil)
	assertAny(false, res.Get(), t)
	assertAny(nil, err, t)

	res, err = matcher.Evaluate("{\"filter\":[{\"value\":0}]}", nil)
	assertAny(false, res.Get(), t)
	assertAny(nil, err, t)

	res, err = matcher.Evaluate("{\"filter\":[{\"not\":{\"var\":\"returning\"}}]}", map[string]interface{}{"returning": true})
	assertAny(false, res.Get(), t)
	assertAny(nil, err, t)

	res, err = matcher.Evaluate("{\"filter\":[{\"not\":{\"var\":\"returning\"}}]}", map[string]interface{}{"returning": false})
	assertAny(true, res.Get(), t)
	assertAny(nil, err, t)
}

func TestComplexNestedAudience(t *testing.T) {
	var matcher = AudienceMatcher{
		Deserializer_: DefaultAudienceDeserializer{},
	}

	complexAudience := `{
		"filter": [{
			"or": [
				[
					{"gte": [{"var": {"path": "age"}}, {"value": 18}]},
					{"lte": [{"var": {"path": "age"}}, {"value": 65}]},
					{"eq": [{"var": {"path": "country"}}, {"value": "US"}]}
				],
				[
					{"gte": [{"var": {"path": "age"}}, {"value": 21}]},
					{"eq": [{"var": {"path": "country"}}, {"value": "CA"}]}
				],
				[
					{"gte": [{"var": {"path": "age"}}, {"value": 16}]},
					{"or": [
						{"eq": [{"var": {"path": "country"}}, {"value": "UK"}]},
						{"eq": [{"var": {"path": "country"}}, {"value": "DE"}]},
						{"eq": [{"var": {"path": "country"}}, {"value": "FR"}]}
					]}
				]
			]
		}]
	}`

	testCases := []struct {
		name     string
		attrs    map[string]interface{}
		expected bool
	}{
		{
			name:     "US adult matches",
			attrs:    map[string]interface{}{"age": 25, "country": "US"},
			expected: true,
		},
		{
			name:     "US minor does not match",
			attrs:    map[string]interface{}{"age": 16, "country": "US"},
			expected: false,
		},
		{
			name:     "CA 21+ matches",
			attrs:    map[string]interface{}{"age": 21, "country": "CA"},
			expected: true,
		},
		{
			name:     "CA under 21 does not match",
			attrs:    map[string]interface{}{"age": 20, "country": "CA"},
			expected: false,
		},
		{
			name:     "UK 16+ matches",
			attrs:    map[string]interface{}{"age": 17, "country": "UK"},
			expected: true,
		},
		{
			name:     "DE 16+ matches",
			attrs:    map[string]interface{}{"age": 16, "country": "DE"},
			expected: true,
		},
		{
			name:     "FR under 16 does not match",
			attrs:    map[string]interface{}{"age": 15, "country": "FR"},
			expected: false,
		},
		{
			name:     "Unknown country does not match",
			attrs:    map[string]interface{}{"age": 30, "country": "JP"},
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := matcher.Evaluate(complexAudience, tc.attrs)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			if res.Get() != tc.expected {
				t.Errorf("Expected %v for %v, got %v", tc.expected, tc.attrs, res.Get())
			}
		})
	}
}

func TestAudienceWithAllOperators(t *testing.T) {
	var matcher = AudienceMatcher{
		Deserializer_: DefaultAudienceDeserializer{},
	}

	testCases := []struct {
		name     string
		filter   string
		attrs    map[string]interface{}
		expected bool
	}{
		{
			name:     "eq operator - equal",
			filter:   `{"filter":[{"eq":[{"var":{"path":"status"}},{"value":"active"}]}]}`,
			attrs:    map[string]interface{}{"status": "active"},
			expected: true,
		},
		{
			name:     "eq operator - not equal",
			filter:   `{"filter":[{"eq":[{"var":{"path":"status"}},{"value":"active"}]}]}`,
			attrs:    map[string]interface{}{"status": "inactive"},
			expected: false,
		},
		{
			name:     "gt operator - greater",
			filter:   `{"filter":[{"gt":[{"var":{"path":"score"}},{"value":100}]}]}`,
			attrs:    map[string]interface{}{"score": 150},
			expected: true,
		},
		{
			name:     "gt operator - equal (should be false)",
			filter:   `{"filter":[{"gt":[{"var":{"path":"score"}},{"value":100}]}]}`,
			attrs:    map[string]interface{}{"score": 100},
			expected: false,
		},
		{
			name:     "gte operator - equal",
			filter:   `{"filter":[{"gte":[{"var":{"path":"score"}},{"value":100}]}]}`,
			attrs:    map[string]interface{}{"score": 100},
			expected: true,
		},
		{
			name:     "lt operator - less",
			filter:   `{"filter":[{"lt":[{"var":{"path":"score"}},{"value":100}]}]}`,
			attrs:    map[string]interface{}{"score": 50},
			expected: true,
		},
		{
			name:     "lte operator - equal",
			filter:   `{"filter":[{"lte":[{"var":{"path":"score"}},{"value":100}]}]}`,
			attrs:    map[string]interface{}{"score": 100},
			expected: true,
		},
		{
			name:     "in operator - substring in string",
			filter:   `{"filter":[{"in":[{"var":{"path":"language"}},{"value":"en"}]}]}`,
			attrs:    map[string]interface{}{"language": "en-US"},
			expected: true,
		},
		{
			name:     "in operator - substring not in string",
			filter:   `{"filter":[{"in":[{"var":{"path":"language"}},{"value":"fr"}]}]}`,
			attrs:    map[string]interface{}{"language": "en-US"},
			expected: false,
		},
		{
			name:     "contains operator - substring in string",
			filter:   `{"filter":[{"contains":[{"var":{"path":"language"}},{"value":"en"}]}]}`,
			attrs:    map[string]interface{}{"language": "en-US"},
			expected: true,
		},
		{
			name:     "contains operator - substring not in string",
			filter:   `{"filter":[{"contains":[{"var":{"path":"language"}},{"value":"fr"}]}]}`,
			attrs:    map[string]interface{}{"language": "en-US"},
			expected: false,
		},
		{
			name:     "contains operator - element in list",
			filter:   `{"filter":[{"contains":[{"var":{"path":"tags"}},{"value":"beta"}]}]}`,
			attrs:    map[string]interface{}{"tags": []interface{}{"alpha", "beta"}},
			expected: true,
		},
		{
			name:     "not operator - negates true",
			filter:   `{"filter":[{"not":[{"var":{"path":"disabled"}}]}]}`,
			attrs:    map[string]interface{}{"disabled": true},
			expected: false,
		},
		{
			name:     "not operator - negates false",
			filter:   `{"filter":[{"not":[{"var":{"path":"disabled"}}]}]}`,
			attrs:    map[string]interface{}{"disabled": false},
			expected: true,
		},
		{
			name:     "match operator - regex match",
			filter:   `{"filter":[{"match":[{"var":{"path":"email"}},{"value":".*@example\\.com$"}]}]}`,
			attrs:    map[string]interface{}{"email": "user@example.com"},
			expected: true,
		},
		{
			name:     "null operator - checks null",
			filter:   `{"filter":[{"null":{"var":{"path":"optional"}}}]}`,
			attrs:    map[string]interface{}{},
			expected: true,
		},
		{
			name:     "null operator - not null",
			filter:   `{"filter":[{"null":{"var":{"path":"optional"}}}]}`,
			attrs:    map[string]interface{}{"optional": "value"},
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := matcher.Evaluate(tc.filter, tc.attrs)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			if res.Get() != tc.expected {
				t.Errorf("Expected %v, got %v", tc.expected, res.Get())
			}
		})
	}
}

func TestAudienceBoundaryValues(t *testing.T) {
	var matcher = AudienceMatcher{
		Deserializer_: DefaultAudienceDeserializer{},
	}

	testCases := []struct {
		name     string
		filter   string
		attrs    map[string]interface{}
		expected bool
	}{
		{
			name:     "zero boundary - gte 0",
			filter:   `{"filter":[{"gte":[{"var":{"path":"value"}},{"value":0}]}]}`,
			attrs:    map[string]interface{}{"value": 0},
			expected: true,
		},
		{
			name:     "zero boundary - gt 0",
			filter:   `{"filter":[{"gt":[{"var":{"path":"value"}},{"value":0}]}]}`,
			attrs:    map[string]interface{}{"value": 0},
			expected: false,
		},
		{
			name:     "negative boundary",
			filter:   `{"filter":[{"lt":[{"var":{"path":"value"}},{"value":0}]}]}`,
			attrs:    map[string]interface{}{"value": -1},
			expected: true,
		},
		{
			name:     "large integer",
			filter:   `{"filter":[{"eq":[{"var":{"path":"value"}},{"value":9007199254740991}]}]}`,
			attrs:    map[string]interface{}{"value": 9007199254740991},
			expected: true,
		},
		{
			name:     "float precision - very small difference",
			filter:   `{"filter":[{"gte":[{"var":{"path":"value"}},{"value":0.1}]}]}`,
			attrs:    map[string]interface{}{"value": 0.1},
			expected: true,
		},
		{
			name:     "float comparison",
			filter:   `{"filter":[{"gt":[{"var":{"path":"value"}},{"value":0.333}]}]}`,
			attrs:    map[string]interface{}{"value": 0.334},
			expected: true,
		},
		{
			name:     "empty string comparison",
			filter:   `{"filter":[{"eq":[{"var":{"path":"value"}},{"value":""}]}]}`,
			attrs:    map[string]interface{}{"value": ""},
			expected: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := matcher.Evaluate(tc.filter, tc.attrs)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			if res.Get() != tc.expected {
				t.Errorf("Expected %v, got %v", tc.expected, res.Get())
			}
		})
	}
}

func TestAudienceNullAttributes(t *testing.T) {
	var matcher = AudienceMatcher{
		Deserializer_: DefaultAudienceDeserializer{},
	}

	testCases := []struct {
		name     string
		filter   string
		attrs    map[string]interface{}
		expected bool
	}{
		{
			name:     "missing attribute with eq",
			filter:   `{"filter":[{"eq":[{"var":{"path":"missing"}},{"value":"test"}]}]}`,
			attrs:    map[string]interface{}{},
			expected: false,
		},
		{
			name:     "missing attribute with null check",
			filter:   `{"filter":[{"null":{"var":{"path":"missing"}}}]}`,
			attrs:    map[string]interface{}{},
			expected: true,
		},
		{
			name:     "explicit null attribute",
			filter:   `{"filter":[{"null":{"var":{"path":"explicit_null"}}}]}`,
			attrs:    map[string]interface{}{"explicit_null": nil},
			expected: true,
		},
		{
			name:     "empty attrs with not null check",
			filter:   `{"filter":[{"not":[{"null":{"var":{"path":"missing"}}}]}]}`,
			attrs:    map[string]interface{}{},
			expected: false,
		},
		{
			name:     "empty attrs with value comparison",
			filter:   `{"filter":[{"gt":[{"var":{"path":"count"}},{"value":5}]}]}`,
			attrs:    map[string]interface{}{},
			expected: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := matcher.Evaluate(tc.filter, tc.attrs)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			if res.Get() != tc.expected {
				t.Errorf("Expected %v, got %v", tc.expected, res.Get())
			}
		})
	}
}

func TestAudienceTypeCoercion(t *testing.T) {
	var matcher = AudienceMatcher{
		Deserializer_: DefaultAudienceDeserializer{},
	}

	testCases := []struct {
		name     string
		filter   string
		attrs    map[string]interface{}
		expected bool
	}{
		{
			name:     "string to number comparison - equal",
			filter:   `{"filter":[{"eq":[{"var":{"path":"value"}},{"value":"100"}]}]}`,
			attrs:    map[string]interface{}{"value": 100},
			expected: true,
		},
		{
			name:     "number to string comparison - equal",
			filter:   `{"filter":[{"eq":[{"var":{"path":"value"}},{"value":100}]}]}`,
			attrs:    map[string]interface{}{"value": "100"},
			expected: true,
		},
		{
			name:     "boolean true to number 1",
			filter:   `{"filter":[{"eq":[{"var":{"path":"value"}},{"value":1}]}]}`,
			attrs:    map[string]interface{}{"value": true},
			expected: true,
		},
		{
			name:     "boolean false to number 0",
			filter:   `{"filter":[{"eq":[{"var":{"path":"value"}},{"value":0}]}]}`,
			attrs:    map[string]interface{}{"value": false},
			expected: true,
		},
		{
			name:     "string true to boolean",
			filter:   `{"filter":[{"eq":[{"var":{"path":"value"}},{"value":true}]}]}`,
			attrs:    map[string]interface{}{"value": "true"},
			expected: true,
		},
		{
			name:     "float to int comparison",
			filter:   `{"filter":[{"eq":[{"var":{"path":"value"}},{"value":10}]}]}`,
			attrs:    map[string]interface{}{"value": 10.0},
			expected: true,
		},
		{
			name:     "int to float comparison",
			filter:   `{"filter":[{"eq":[{"var":{"path":"value"}},{"value":10.0}]}]}`,
			attrs:    map[string]interface{}{"value": 10},
			expected: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := matcher.Evaluate(tc.filter, tc.attrs)
			if err != nil {
				t.Fatalf("Unexpected error: %v", err)
			}
			if res.Get() != tc.expected {
				t.Errorf("Expected %v, got %v", tc.expected, res.Get())
			}
		})
	}
}

func TestMembershipOnIncompatibleMapKeysServesControl(t *testing.T) {
	for _, op := range []string{"in", "contains"} {
		var experiment = ruleExperiment("exp", "")
		experiment.Split = []float64{0, 1, 0}
		experiment.Audience = `{"filter":[{"` + op + `":[{"var":{"path":"tags"}},{"value":"beta"}]}]}`
		experiment.AudienceStrict = true
		var ctx, _ = newRuleContext(t, "production", withUnit(), experiment)
		assertAny(nil, ctx.SetAttribute("tags", map[int]string{1: "beta"}), t)

		assertAny(0, treatment(t, ctx, "exp"), t)
		assertAny(true, expectExposures(t, ctx, 1)[0].AudienceMismatch, t)
	}
}

func TestMembershipOnNestedIncompatibleMapKeysServesControl(t *testing.T) {
	for _, op := range []string{"in", "contains"} {
		var experiment = ruleExperiment("exp", "")
		experiment.Split = []float64{0, 1, 0}
		experiment.Audience = `{"filter":[{"` + op + `":[{"var":"groups/1"},{"value":"beta"}]}]}`
		experiment.AudienceStrict = true
		var ctx, _ = newRuleContext(t, "production", withUnit(), experiment)
		assertAny(nil, ctx.SetAttribute("groups", map[int][]string{1: {"beta"}}), t)

		assertAny(0, treatment(t, ctx, "exp"), t)
		assertAny(true, expectExposures(t, ctx, 1)[0].AudienceMismatch, t)
	}
}

func TestMembershipOnNegativeListIndexServesControl(t *testing.T) {
	for _, op := range []string{"in", "contains"} {
		var experiment = ruleExperiment("exp", "")
		experiment.Split = []float64{0, 1, 0}
		experiment.Audience = `{"filter":[{"` + op + `":[{"var":"groups/-1"},{"value":"beta"}]}]}`
		experiment.AudienceStrict = true
		var ctx, _ = newRuleContext(t, "production", withUnit(), experiment)
		assertAny(nil, ctx.SetAttribute("groups", []string{"beta"}), t)

		assertAny(0, treatment(t, ctx, "exp"), t)
		assertAny(true, expectExposures(t, ctx, 1)[0].AudienceMismatch, t)
	}
}

func TestNullOperatorArgumentsDoNotPanicReads(t *testing.T) {
	for _, op := range []string{"in", "contains", "eq", "match", "and", "or"} {
		var experiment = ruleExperiment("exp", "")
		experiment.Split = []float64{0, 1, 0}
		experiment.Audience = `{"filter":[{"` + op + `":null}]}`
		var ctx, _ = newRuleContext(t, "production", withUnit(), experiment)
		assertAny(1, treatment(t, ctx, "exp"), t)
		var peek, err = ctx.PeekTreatment("exp")
		assertAny(nil, err, t)
		assertAny(1, peek, t)
		var value, verr = ctx.GetVariableValue("color", nil)
		assertAny(nil, verr, t)
		assertAny("green", value, t)
	}
}

type selfPointer *selfPointer

func TestMembershipOnCyclicAttributesReturns(t *testing.T) {
	var cyclic = []interface{}{nil}
	cyclic[0] = cyclic
	var other = []interface{}{nil}
	other[0] = other
	var pointer selfPointer
	pointer = &pointer
	var boxA, boxB interface{}
	boxA = [1]*interface{}{&boxA}
	boxB = [1]*interface{}{&boxB}
	for _, attrs := range []map[string]interface{}{
		{"a": cyclic, "b": other},
		{"a": []interface{}{pointer}, "b": pointer},
		{"a": []interface{}{boxA}, "b": boxB},
	} {
		for _, op := range []string{"in", "contains"} {
			var experiment = ruleExperiment("exp", "")
			experiment.Split = []float64{0, 1, 0}
			experiment.Audience = `{"filter":[{"` + op + `":[{"var":"a"},{"var":"b"}]}]}`
			experiment.AudienceStrict = true
			var ctx, _ = newRuleContext(t, "production", withUnit(), experiment)
			for name, value := range attrs {
				assertAny(nil, ctx.SetAttribute(name, value), t)
			}
			type reads struct {
				variant   int
				value     interface{}
				err, err2 error
			}
			var done = make(chan reads, 1)
			go func() {
				var r reads
				r.variant, r.err = ctx.GetTreatment("exp")
				r.value, r.err2 = ctx.GetVariableValue("color", nil)
				done <- r
			}()
			select {
			case r := <-done:
				assertAny(nil, r.err, t)
				assertAny(nil, r.err2, t)
				assertAny(1, r.variant, t)
				assertAny("green", r.value, t)
			case <-time.After(5 * time.Second):
				t.Fatalf("%s on a cyclic attribute did not return", op)
			}
		}
	}
}

// nestedList is value wrapped in n single-element lists.
func nestedList(n int, value interface{}) interface{} {
	for i := 0; i < n; i++ {
		value = []interface{}{value}
	}
	return value
}

// sharedList is n levels of a two-element list whose elements are the same
// list one level down, so it has 2^n paths but no cycle.
func sharedList(n int) interface{} {
	var value interface{} = "leaf"
	for i := 0; i < n; i++ {
		value = []interface{}{value, value}
	}
	return value
}

// wideList is n levels of a list of width copies of the same list one level
// down.
func wideList(width int, n int) interface{} {
	var value interface{} = "leaf"
	for i := 0; i < n; i++ {
		var level = make([]interface{}, width)
		for j := range level {
			level[j] = value
		}
		value = level
	}
	return value
}

// selfList is a list of width elements, each the list itself.
func selfList(width int) interface{} {
	var list = make([]interface{}, width)
	for j := range list {
		list[j] = list
	}
	return list
}

// selfArray is a pointer to a two-element array whose elements are the
// pointer itself.
func selfArray() interface{} {
	var array = &[2]interface{}{}
	array[0], array[1] = array, array
	return array
}

// sharedArray is n levels of a pointer to a 16-element array of the same
// pointer one level down.
func sharedArray(n int) interface{} {
	var value interface{} = "leaf"
	for i := 0; i < n; i++ {
		var array = &[16]interface{}{}
		for j := range array {
			array[j] = value
		}
		value = array
	}
	return value
}

// sharedValueArray is n levels of a 16-element array, held by value, of the
// same array one level down.
func sharedValueArray(n int) interface{} {
	var value interface{} = "leaf"
	for i := 0; i < n; i++ {
		var array [16]interface{}
		for j := range array {
			array[j] = value
		}
		value = array
	}
	return value
}

// sameAddressPair is a long list ending in two arrays of different types that
// start at the same address: a pointer to a nested array and to its first
// element. With left, both entries are the outer pointer.
func sameAddressPair(left bool) interface{} {
	var outer = &[1][1]interface{}{{"x"}}
	var list = make([]interface{}, 0, 302)
	for i := 0; i < 300; i++ {
		list = append(list, float64(i))
	}
	if left {
		return append(list, outer, outer)
	}
	return append(list, outer, &outer[0])
}

// pairArray is n levels of a two-element array, held by value, of the same
// value one level down: the smallest array recorded by its box.
func pairArray(n int) interface{} {
	var value interface{} = "leaf"
	for i := 0; i < n; i++ {
		value = [2]interface{}{value, value}
	}
	return value
}

// staggeredB and staggeredD nest shared arrays so that, at every other level,
// one side is an array reached by indexing another array, with no interface
// of its own.
func staggeredB(value interface{}) interface{} {
	return [2]interface{}{value, value}
}

func staggeredD(n int, value interface{}) interface{} {
	for i := 0; i < n; i++ {
		var b = [2]interface{}{value, value}
		value = [2][2]interface{}{b, b}
	}
	return value
}

type stringerArray [16]fmt.Stringer

func (stringerArray) String() string { return "array" }

// sharedStringerArray is sharedValueArray boxed in fmt.Stringer instead of
// interface{}.
func sharedStringerArray(n int) interface{} {
	var value fmt.Stringer = stringerArray{}
	for i := 0; i < n; i++ {
		var array stringerArray
		for j := range array {
			array[j] = value
		}
		value = array
	}
	return value
}

// pointerArray is an array whose interface box holds its only element, a
// pointer, as the box's data word.
type pointerArray [1]*pointerArray

// pointerShapedPair is a long list ending in a pointerArray boxed by value
// and then, with left, that same value again, or otherwise the different
// array its element points to.
func pointerShapedPair(left bool) interface{} {
	var inner = &pointerArray{}
	var outer = pointerArray{inner}
	var list = make([]interface{}, 0, 302)
	for i := 0; i < 300; i++ {
		list = append(list, float64(i))
	}
	if left {
		return append(list, outer, outer)
	}
	return append(list, outer, inner)
}

func TestMembershipOnDeepAndSharedAttributesMatches(t *testing.T) {
	var selfMapA = map[string]interface{}{}
	selfMapA["x"] = selfMapA
	var selfMapB = map[string]interface{}{}
	selfMapB["x"] = selfMapB
	var cases = []struct {
		name     string
		haystack interface{}
		needle   interface{}
		variant  int
	}{
		{"deep equal lists", []interface{}{nestedList(70, "x")}, nestedList(70, "x"), 1},
		{"deep different lists", []interface{}{nestedList(70, "x")}, nestedList(70, "y"), 0},
		{"shared sublists", []interface{}{sharedList(40)}, sharedList(40), 1},
		{"self-containing maps", []interface{}{selfMapA}, selfMapB, 1},
		{"wide shared sublists", []interface{}{wideList(16, 12)}, wideList(16, 12), 1},
		{"wide self-containing lists", []interface{}{selfList(16)}, selfList(16), 1},
		{"self-containing array pointers", []interface{}{selfArray()}, selfArray(), 1},
		{"shared array pointers", []interface{}{sharedArray(8)}, sharedArray(8), 1},
		{"very deep equal lists", []interface{}{nestedList(100000, "x")}, nestedList(100000, "x"), 1},
		{"shared value arrays", []interface{}{sharedValueArray(12)}, sharedValueArray(12), 1},
		{"lists of shared array pointers", []interface{}{wideList(16, 12)}, sharedArray(12), 1},
		{"different types at one address", []interface{}{sameAddressPair(true)}, sameAddressPair(false), 0},
		{"shared value arrays behind an interface with methods", []interface{}{sharedStringerArray(12)}, sharedStringerArray(12), 1},
		{"pointer-shaped value array and its pointee", []interface{}{pointerShapedPair(true)}, pointerShapedPair(false), 0},
		{"shared two-element value arrays", []interface{}{pairArray(30)}, pairArray(30), 1},
		{"shared arrays boxed at alternating levels", []interface{}{staggeredB(staggeredD(13, "leaf"))}, staggeredD(13, staggeredB("leaf")), 1},
	}
	for _, c := range cases {
		for _, op := range []string{"in", "contains"} {
			var experiment = ruleExperiment("exp", "")
			experiment.Split = []float64{0, 1, 0}
			experiment.Audience = `{"filter":[{"` + op + `":[{"var":"h"},{"var":"n"}]}]}`
			experiment.AudienceStrict = true
			var ctx, _ = newRuleContext(t, "production", withUnit(), experiment)
			assertAny(nil, ctx.SetAttribute("h", c.haystack), t)
			assertAny(nil, ctx.SetAttribute("n", c.needle), t)
			type read struct {
				variant int
				err     error
			}
			var done = make(chan read, 1)
			go func() {
				var variant, err = ctx.GetTreatment("exp")
				done <- read{variant, err}
			}()
			select {
			case r := <-done:
				assertAny(nil, r.err, t)
				if variant := r.variant; variant != c.variant {
					t.Errorf("%s, %s: variant %d, want %d", c.name, op, variant, c.variant)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s, %s: read did not return", c.name, op)
			}
		}
	}
}
