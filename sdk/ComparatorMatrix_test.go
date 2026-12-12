package sdk

import (
	"testing"
	"time"
)

type matrixNode struct {
	Next *matrixNode
	Tag  string
}

type matrixPair struct{ a, b interface{} }

// matrixPairs is n levels of a struct whose two unexported fields hold the
// same box of the struct one level down.
func matrixPairs(n int) matrixPair {
	var node = matrixPair{"a", "b"}
	for i := 0; i < n; i++ {
		var boxed interface{} = node
		node = matrixPair{boxed, boxed}
	}
	return node
}

func matrixCycles() (cyclicSlice func() []interface{}, cyclicMap func() map[string]interface{}, cyclicStruct func(string) *matrixNode) {
	cyclicSlice = func() []interface{} {
		var s = []interface{}{"x", nil}
		s[1] = s
		return s
	}
	cyclicMap = func() map[string]interface{} {
		var m = map[string]interface{}{"tag": "beta"}
		m["self"] = m
		return m
	}
	cyclicStruct = func(tag string) *matrixNode {
		var n = &matrixNode{Tag: tag}
		n.Next = n
		return n
	}
	return
}

// mixedKeyPair is a candidate and needle whose map pairs are compatible in
// the order they are compared, with a self-containing list appended to each.
func mixedKeyPair() ([]interface{}, []interface{}) {
	var c = map[string]interface{}{"tag": "beta"}
	var candidate = []interface{}{map[interface{}]interface{}{"tag": "beta"}, c, c}
	var shared = map[interface{}]interface{}{"tag": "beta"}
	var needle = []interface{}{shared, shared, map[string]interface{}{"tag": "beta"}}
	var x, y = []interface{}{nil}, []interface{}{nil}
	x[0], y[0] = x, y
	return append(candidate, x), append(needle, y)
}

type matrixStringer string

func (s matrixStringer) String() string { return string(s) }

// The comparator through public treatment reads: cycles in lists, maps and
// structs, shared parts, values behind interfaces, each in both operand
// orders, with eq, in and contains under a strict audience. Every read must
// return within its bound and serve the variant the comparison decides.
func TestComparatorRegressionMatrix(t *testing.T) {
	var cyclicSlice, cyclicMap, cyclicStruct = matrixCycles()
	var left, right = matrixPairs(22), matrixPairs(22)
	var candidate, needle = mixedKeyPair()
	type side struct{ a, b interface{} }
	var cases = []struct {
		name string
		op   string
		// forward compares (a, b), reverse (b, a); for in and contains, the
		// first is the one element of the list searched. The values are
		// whether each order matches.
		values           side
		forward, reverse bool
	}{
		{"cyclic lists", "eq", side{cyclicSlice(), cyclicSlice()}, true, true},
		{"cyclic lists, in", "in", side{cyclicSlice(), cyclicSlice()}, true, true},
		{"cyclic maps", "eq", side{cyclicMap(), cyclicMap()}, true, true},
		{"cyclic maps, contains", "contains", side{cyclicMap(), cyclicMap()}, true, true},
		{"cyclic structs", "eq", side{cyclicStruct("beta"), cyclicStruct("beta")}, true, true},
		{"cyclic structs, different", "eq", side{cyclicStruct("beta"), cyclicStruct("alpha")}, false, false},
		{"cyclic structs in lists", "in", side{cyclicStruct("beta"), cyclicStruct("beta")}, true, true},
		{"shared struct fields, pointer and value", "eq", side{[]interface{}{&left}, []interface{}{right}}, true, true},
		{"shared struct fields, in", "in", side{[]interface{}{&left}, []interface{}{right}}, true, true},
		{"shared struct fields, unequal", "eq", side{[]interface{}{&left}, []interface{}{matrixPair{"a", matrixPairs(21)}}}, false, false},
		{"shared sublists", "eq", side{nestedShared(40), nestedShared(40)}, true, true},
		{"mixed-key maps with a cycle", "in", side{candidate, needle}, true, false},
		{"mixed-key maps with a cycle, contains", "contains", side{candidate, needle}, true, false},
		{"shared arrays boxed at alternating levels", "in", side{staggeredB(staggeredD(13, "leaf")), staggeredD(13, staggeredB("leaf"))}, true, true},
		{"pointer chain past 64 levels and nil", "in", side{[]interface{}{chain(70, "x")}, []interface{}{nil}}, false, false},
		{"pointer chains past 64 levels to different leaves", "in", side{[]interface{}{chain(70, "x")}, []interface{}{chain(70, "y")}}, false, false},
		{"pointer chains past 64 levels to one leaf", "in", side{[]interface{}{chain(70, "x")}, []interface{}{chain(70, "x")}}, true, true},
		// SetAttribute boxes every value in interface{}, so a declared
		// interface type cannot reach a read; TestCompareInterfaceOperandsByConcreteValue
		// covers it through Evaluator.Compare.
		{"named string values with methods", "eq", side{matrixStringer("beta"), matrixStringer("beta")}, true, true},
		{"named string values with methods, in", "in", side{matrixStringer("beta"), matrixStringer("beta")}, true, true},
	}
	for _, c := range cases {
		for _, reversed := range []bool{false, true} {
			var a, b, want = c.values.a, c.values.b, c.forward
			if reversed {
				a, b, want = b, a, c.reverse
			}
			if c.op != "eq" {
				// Membership looks for b in a list holding a.
				a = []interface{}{a}
			}
			var experiment = ruleExperiment("exp", "")
			experiment.Split = []float64{0, 1, 0}
			experiment.Audience = `{"filter":[{"` + c.op + `":[{"var":"a"},{"var":"b"}]}]}`
			experiment.AudienceStrict = true
			var ctx, _ = newRuleContext(t, "production", withUnit(), experiment)
			assertAny(nil, ctx.SetAttribute("a", a), t)
			assertAny(nil, ctx.SetAttribute("b", b), t)
			type read struct {
				variant int
				err     error
			}
			var done = make(chan read, 1)
			var start = time.Now()
			go func() {
				var variant, err = ctx.GetTreatment("exp")
				done <- read{variant, err}
			}()
			select {
			case r := <-done:
				if elapsed := time.Since(start); elapsed > 5*time.Second {
					t.Errorf("%s, reversed=%v: read took %v", c.name, reversed, elapsed)
				}
				assertAny(nil, r.err, t)
				var wantVariant = 0
				if want {
					wantVariant = 1
				}
				if r.variant != wantVariant {
					t.Errorf("%s, reversed=%v: variant %d, want %d", c.name, reversed, r.variant, wantVariant)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s, reversed=%v: read did not return", c.name, reversed)
			}
		}
	}
}

// nestedShared is n levels of a two-element list whose elements are the same
// list one level down.
func nestedShared(n int) interface{} {
	var value interface{} = "leaf"
	for i := 0; i < n; i++ {
		value = []interface{}{value, value}
	}
	return value
}

// chain is n pointers to interfaces leading to leaf.
func chain(n int, leaf interface{}) interface{} {
	var value = leaf
	for i := 0; i < n; i++ {
		var box = value
		value = &box
	}
	return value
}
