package eval

import (
	"reflect"
	"testing"
)

// orderedCycle is a cycle of n maps, each holding the next under "next"; the
// maps at the places anyAt picks have interface{} keys, the others string
// keys.
func orderedCycle(n int, anyAt func(int) bool) interface{} {
	var nodes = make([]interface{}, n)
	for i := range nodes {
		if anyAt(i) {
			nodes[i] = map[interface{}]interface{}{}
		} else {
			nodes[i] = map[string]interface{}{}
		}
	}
	for i := range nodes {
		var next = nodes[(i+1)%n]
		if m, ok := nodes[i].(map[interface{}]interface{}); ok {
			m["next"] = next
		} else {
			nodes[i].(map[string]interface{})["next"] = next
		}
	}
	return nodes[0]
}

// The pair-by-pair comparison of clashing cycles stops at orderedFactor times
// the pairs of the first walk, so each candidate costs time linear in its
// size, and a later candidate has the same bound as an earlier one.
func TestOrderedComparisonIsBoundedByTheFirstWalk(t *testing.T) {
	for _, n := range []int{30, 300, 3000} {
		var lhs = reflect.ValueOf([]interface{}{orderedCycle(n, func(i int) bool { return i == 0 })})
		var rhs = reflect.ValueOf([]interface{}{orderedCycle(n+1, func(i int) bool { return i != 1 })})
		var tr tracker
		if !tr.run(lhs, rhs, false) || !tr.asymmetric {
			t.Fatalf("n=%d: the first walk did not defer to the ordered one", n)
		}
		if tr.orientedEquals(lhs, rhs) {
			t.Fatalf("n=%d: clashing cycles compared equal", n)
		}
		if tr.orderedSteps > orderedFactor*tr.steps+1 {
			t.Errorf("n=%d: ordered walk took %d pairs, first walk %d", n, tr.orderedSteps, tr.steps)
		}
	}
}
