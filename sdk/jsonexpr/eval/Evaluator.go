package eval

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unsafe"

	"github.com/absmartly/go-sdk/sdk/jsonexpr/internal/membership"
)

type Evaluator struct {
	Operators map[string]Operator
	Vars      map[string]interface{}
}

func (e Evaluator) Evaluate(expr reflect.Value) interface{} {
	if expr.Kind() == reflect.Slice || expr.Kind() == reflect.Array {
		return e.Operators["and"].Evaluate(e, expr.Interface())
	} else if expr.Kind() == reflect.Map {
		var entry = expr.MapRange()
		if !entry.Next() {
			return nil
		}
		var op = e.Operators[entry.Key().String()]
		if op != nil {
			return op.Evaluate(e, entry.Value().Interface())
		}
	}
	return nil
}

func (e Evaluator) Compare(lhs reflect.Value, rhs reflect.Value) interface{} {
	var s = session{budget: sessionBudget}
	return e.compare(lhs, rhs, &s)
}

// compare is Compare within session s.
func (e Evaluator) compare(lhs reflect.Value, rhs reflect.Value, s *session) interface{} {
	if lhs.IsValid() && rhs.IsValid() {
		if lhs.IsZero() && rhs.IsZero() {
			return 0
		} else if lhs.Interface() == nil && rhs.Interface() == nil {
			return 0
		}
	}
	// After the zero shortcut, which compares the operands as given: a
	// json.Number zero is not the empty string.
	lhs = numberValue(lhs)

	if lhs.Kind() == reflect.Int || lhs.Kind() == reflect.Float64 {
		var rvalue, rerror = e.NumberConvert(rhs)
		var lvalue, lerror = e.NumberConvert(lhs)
		if rerror == nil && lerror == nil {
			if lvalue == rvalue {
				return 0
			} else if lvalue > rvalue {
				return 1
			} else {
				return -1
			}
		}
	} else if lhs.Kind() == reflect.String {
		var rvalue, rerror = e.StringConvert(rhs)
		if rerror == nil {
			return strings.Compare(lhs.String(), rvalue)
		}
	} else if lhs.Kind() == reflect.Bool {
		var rvalue = e.BooleanConvert(rhs)

		if lhs.Bool() == rvalue {
			return 0
		} else if lhs.Bool() {
			return 1
		} else {
			return -1
		}
	}

	if s.isCollection(lhs) && s.isCollection(rhs) {
		if s.deepEquals(lhs, rhs) {
			return 0
		}
		return nil
	}

	if lhs.IsValid() && rhs.IsValid() && lhs.Kind() == rhs.Kind() {
		// v1.4.0 compared lhs.Interface() and rhs.Interface(): the values two
		// interface operands hold, whatever interface types they are declared as.
		if s.strictEquals(held(lhs), held(rhs)) {
			return 0
		}
	}

	if !lhs.IsValid() && !rhs.IsValid() {
		return 0
	}

	return nil
}

func (e Evaluator) BooleanConvert(x reflect.Value) bool {
	x = numberValue(x)
	if x.Kind() == reflect.Bool {
		return x.Bool()
	} else if x.Kind() == reflect.String {
		var str = x.String()
		return str != "false" && str != "0" && str != ""
	} else if kind := x.Kind(); kind >= reflect.Int && kind <= reflect.Int64 {
		return x.Int() != 0
	} else if kind >= reflect.Uint && kind <= reflect.Uintptr {
		return x.Uint() != 0
	} else if kind == reflect.Float32 || kind == reflect.Float64 {
		return x.Float() != 0
	} else if x.IsValid() && (x.Interface() == false || x.Interface() == "false" || x.Interface() == "[false]") {
		return false
	} else if x.IsValid() && (x.Interface() == true || x.Interface() == "true" || x.Interface() == "[true]") {
		return true
	} else if !x.IsValid() {
		return false
	}

	kind := x.Kind()
	if kind == reflect.Chan || kind == reflect.Func || kind == reflect.Interface ||
		kind == reflect.Map || kind == reflect.Ptr || kind == reflect.Slice {
		return !x.IsNil()
	}

	return true
}

func (e Evaluator) NumberConvert(x reflect.Value) (float64, error) {
	x = numberValue(x)
	if x.Kind() == reflect.Bool {
		if x.Bool() {
			return 1.0, nil
		} else {
			return 0.0, nil
		}
	} else if x.Kind() == reflect.String {
		if s, err := strconv.ParseFloat(x.String(), 64); err == nil {
			return s, nil
		}
	} else if x.Kind() == reflect.Int {
		return float64(x.Int()), nil
	} else if x.Kind() == reflect.Float64 {
		return x.Float(), nil
	}
	return 0.0, errors.New("can't convert number")
}

func (e Evaluator) StringConvert(x reflect.Value) (string, error) {
	if x.IsValid() && x.Type() == jsonNumberType {
		if number := numberValue(x); number.Kind() == reflect.Float64 {
			return jsNumberString(number.Float()), nil
		}
	}
	if x.Kind() == reflect.Bool {
		return strconv.FormatBool(x.Bool()), nil
	} else if x.Kind() == reflect.String {
		return x.String(), nil
	} else if x.Kind() == reflect.Int {
		return strconv.FormatInt(x.Int(), 10), nil
	} else if x.Kind() == reflect.Float64 {
		return strconv.FormatFloat(x.Float(), 'g', 16, 64), nil
	}
	return "", errors.New("can't convert string")
}

func (e Evaluator) ExtractVar(path string) interface{} {
	var frags = strings.Split(path, "/")

	var target interface{}
	if e.Vars != nil {
		target = e.Vars
	}

	for i := 0; i < len(frags); i++ {
		var tp = reflect.TypeOf(target)
		if tp == nil {
			return nil
		}
		var vlof = reflect.ValueOf(target)
		var value interface{}
		if tp.Kind() == reflect.Slice || tp.Kind() == reflect.Array {
			if result, err := strconv.ParseInt(frags[i], 10, 32); err == nil {
				if result < 0 || vlof.Len() <= int(result) {
					return nil
				}
				var tmp = vlof.Index(int(result))
				if tmp.IsValid() && !tmp.IsZero() {
					value = tmp.Interface()
				}
			}
		} else if m, ok := target.(map[string]interface{}); ok {
			value = m[frags[i]]
		} else if tp.Kind() == reflect.Map {
			// A path segment is a string: MapIndex panics on a map whose keys
			// cannot hold one, so such a map has no value at that path.
			var keyType = tp.Key()
			if keyType == stringType || keyType.Kind() == reflect.String || stringType.AssignableTo(keyType) {
				var key = reflect.ValueOf(frags[i])
				if keyType != stringType && keyType.Kind() == reflect.String {
					key = key.Convert(keyType)
				}
				var tmp = vlof.MapIndex(key)
				if tmp.IsValid() && !tmp.IsZero() {
					value = tmp.Interface()
				}
			}
		}

		if value != nil {
			target = value
			continue
		}

		return nil
	}

	return target
}

var jsonNumberType = reflect.TypeOf(json.Number(""))

var stringType = reflect.TypeOf("")

// numberValue is a json.Number (a value decoded with UseNumber) as the
// float64 it denotes, as the JS SDK holds every JSON number: a literal
// beyond float64 is ±Infinity, as in JavaScript. Any other value, and a
// json.Number that is not a JSON number literal ("NaN", "Inf"), is returned
// unchanged.
func numberValue(x reflect.Value) reflect.Value {
	if x.IsValid() && x.Type() == jsonNumberType {
		var text = x.String()
		if len(text) > 0 && (text[0] == '-' || text[0] >= '0' && text[0] <= '9') && json.Valid([]byte(text)) {
			// A range error still returns the ±Inf the literal rounds to.
			var f, _ = strconv.ParseFloat(text, 64)
			return reflect.ValueOf(f)
		}
	}
	return x
}

// held is the value the interface v holds, the zero Value for a nil one, and
// any other v unchanged.
func held(v reflect.Value) reflect.Value {
	if v.Kind() == reflect.Interface {
		return v.Elem()
	}
	return v
}

func collectionKind(v reflect.Value) bool {
	return v.Kind() == reflect.Slice || v.Kind() == reflect.Array || v.Kind() == reflect.Map
}

func toFloat(v reflect.Value) (float64, bool) {
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(v.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(v.Uint()), true
	case reflect.Float32, reflect.Float64:
		return v.Float(), true
	}
	return 0, false
}

// The direct path keeps no state: ordinary audience values, and lists of up
// to about two million elements in one session, compare there as in v1.4.0,
// without allocating. It hands over to the tracked path when a comparison
// goes deeper than directDepth, which a cycle does at once and which keeps
// the recursion on the goroutine stack small, or when the comparisons of
// one session take more than sessionBudget steps, which bounds the work a
// value with many shared parts can cost before the tracked path takes over.
const (
	sessionBudget  = 1 << 21
	directDepth    = 1 << 12
	strictSteps    = 1 << 6
	orderedFactor  = 4
	orderedFloor   = 1 << 12
	orderedCeiling = 1 << 19
)

// session is the state of one Compare, or of the comparisons the in operator
// makes between its needle and each element of a list.
type session struct {
	budget   int
	resolved map[resolveKey]resolution
	// unequal holds the pairs of lists, maps and pointers the tracked path
	// found unequal, so the comparisons of a session, such as the in
	// operator's needle against each element of a list, find a difference
	// they already found at once.
	unequal map[[2]identity]bool
	// orderedSpent is how many pairs orientedEquals compared again for
	// cyclic values in this session, up to orderedCeiling.
	orderedSpent int
}

func init() {
	membership.Contains = func(list reflect.Value, needle reflect.Value) bool {
		var e Evaluator
		var s = session{budget: sessionBudget}
		for i := 0; i < list.Len(); i++ {
			var result = e.compare(reflect.ValueOf(list.Index(i).Interface()), needle, &s)
			if result != nil && reflect.ValueOf(result).Int() == 0 {
				return true
			}
		}
		return false
	}
}

func (s *session) isCollection(v reflect.Value) bool {
	if s.budget > 0 {
		var budget = s.budget
		var unwrapped = numberValue(directUnwrap(v, &budget))
		if budget >= 0 {
			s.budget = budget
			return collectionKind(unwrapped)
		}
	}
	s.budget = -1
	var r resolution
	r, s.resolved = resolve(v, s.resolved)
	return collectionKind(r.value)
}

func (s *session) deepEquals(lhs reflect.Value, rhs reflect.Value) bool {
	if s.budget > 0 {
		var budget = s.budget
		var equal = directEquals(lhs, rhs, &budget, 0)
		if budget >= 0 {
			s.budget = budget
			return equal
		}
	}
	s.budget = -1
	return trackedEquals(lhs, rhs, false, s)
}

// strictEquals is reflect.DeepEqual(lhs.Interface(), rhs.Interface()) for
// the values Compare does not convert, on the same direct and tracked paths
// as deepEquals, so a struct or a pointer with cycles, shared parts or deep
// nesting cannot overflow the stack or take super-linear time.
func (s *session) strictEquals(lhs reflect.Value, rhs reflect.Value) bool {
	if s.budget > 0 {
		var budget, st = s.budget, strictState{steps: strictSteps}
		var equal = directStrict(lhs, rhs, &budget, &st, 0)
		if budget >= 0 {
			s.budget = budget
			return equal
		}
	}
	s.budget = -1
	return trackedEquals(lhs, rhs, true, s)
}

// trackedEquals is deepEquals, or strictEquals when strict, on the tracked
// path, sharing the session's pointer resolutions and failed pairs with its
// other comparisons.
func trackedEquals(lhs reflect.Value, rhs reflect.Value, strict bool, s *session) bool {
	var t = tracker{resolved: s.resolved, unequal: s.unequal}
	var equal = t.run(lhs, rhs, strict)
	if equal && t.asymmetric && t.mapsLeftOut {
		// orientedEquals needs every pair of maps, also those compared in
		// place, which the first walk did not keep: walk again keeping them.
		// Only a walk that met maps of different key types pays for this.
		t = tracker{resolved: t.resolved, unequal: t.unequal, keepMaps: true}
		equal = t.run(lhs, rhs, strict)
	}
	if equal && t.asymmetric {
		equal = t.orientedEquals(lhs, rhs, s)
	}
	s.resolved, s.unequal = t.resolved, t.unequal
	return equal
}

// orientedEquals settles a comparison that met maps whose key types differ.
// A map's keys are looked up in the other map only when its key type is
// assignable to the other's (a map[string] matches a map[interface{}], but
// not the other way round), so joining pairs by transitivity may have
// skipped a pair that fails that test.
//
// Every pair the comparison reaches lies within a group of values it found
// equal, so the comparison holds when, in every group, each key type of a map
// reached from the left value is assignable to each key type of a map
// reached from the right one. That check is linear. When it fails, the
// values are compared again pair by pair, in order: an acyclic value costs
// no more than v1.4.0's own walk. That walk joins only identical pairs of
// lists and maps, whose order decides a map's key direction; pairs compared
// as reflect.DeepEqual does, structs and the pointers between them, need
// identical types and are joined as in the first walk, so a cycle of
// structs costs no more than there. When either value holds a cycle of
// lists or maps, two such cycles of coprime lengths p and q take about p*q
// pairs, so the walk stops after orderedFactor times the pairs of the first
// walk, plus orderedFloor, and the values are then unequal: cycles of more
// than about 60 lists or maps against ones of a different length, or many
// repeated references to shared lists or maps, can then compare unequal.
// v1.4.0 never found a cyclic value equal (it either found a difference or
// overflowed the stack). Each comparison has its own bound,
// so earlier candidates of an in operator do not use up a later one's
// below orderedCeiling, a ceiling on these pairs across the whole session:
// about 80 clashing candidates holding cycles of 300 maps reach it, and
// later candidates that need the ordered walk are then unequal.
func (t *tracker) orientedEquals(lhs reflect.Value, rhs reflect.Value, s *session) bool {
	t.addInPlaceMaps()
	var lreach, lcyclic = t.reach(t.roots[0])
	var rreach, rcyclic = t.reach(t.roots[1])
	type keyTypes struct{ lhs, rhs []reflect.Type }
	var groups = map[int]*keyTypes{}
	for id, keys := range t.keyTypes {
		if keys == nil || (!lreach[id] && !rreach[id]) {
			continue
		}
		var root = t.find(id)
		var g = groups[root]
		if g == nil {
			g = &keyTypes{}
			groups[root] = g
		}
		for _, key := range keys {
			if lreach[id] {
				g.lhs = appendType(g.lhs, key)
			}
			if rreach[id] {
				g.rhs = appendType(g.rhs, key)
			}
		}
	}
	var assignable = true
	for _, g := range groups {
		for _, l := range g.lhs {
			for _, r := range g.rhs {
				if !l.AssignableTo(r) {
					assignable = false
				}
			}
		}
	}
	if assignable {
		return true
	}
	var exact = tracker{resolved: t.resolved, unequal: t.unequal, ordered: true}
	var cyclic = lcyclic || rcyclic
	if cyclic {
		var left = orderedCeiling - s.orderedSpent
		if left <= 0 {
			return false
		}
		exact.limit = orderedFactor*t.steps + orderedFloor
		if exact.limit > left {
			exact.limit = left
		}
	}
	var equal = exact.run(lhs, rhs, false)
	if cyclic {
		s.orderedSpent += exact.steps
	}
	t.resolved, t.unequal, t.orderedSteps = exact.resolved, exact.unequal, exact.steps
	return equal
}

func appendType(types []reflect.Type, typ reflect.Type) []reflect.Type {
	for _, have := range types {
		if have == typ {
			return types
		}
	}
	return append(types, typ)
}

// reach marks the identities reachable from root, and reports whether one of
// them is reachable from itself.
func (t *tracker) reach(root int) ([]bool, bool) {
	var reached = make([]bool, len(t.parent))
	if root < 0 {
		return reached, false
	}
	var onPath = make([]bool, len(t.parent))
	var cyclic bool
	type frame struct{ id, next int }
	var stack = []frame{{root, 0}}
	reached[root], onPath[root] = true, true
	for len(stack) > 0 {
		var top = &stack[len(stack)-1]
		if top.next < len(t.children[top.id]) {
			var child = t.children[top.id][top.next]
			top.next++
			if onPath[child] {
				cyclic = true
			} else if !reached[child] {
				reached[child], onPath[child] = true, true
				stack = append(stack, frame{child, 0})
			}
			continue
		}
		onPath[top.id] = false
		stack = stack[:len(stack)-1]
	}
	return reached, cyclic
}

// directEquals is v1.4.0's deepEquals, one step of the budget per pair and
// per pointer or interface followed, at nesting depth. It reports an unequal
// pair as soon as it finds one; when it runs out of budget or depth first it
// sets the budget below zero, its result is meaningless and the caller
// starts again on the tracked path.
func directEquals(lhs reflect.Value, rhs reflect.Value, budget *int, depth int) bool {
	if *budget--; *budget < 0 || depth > directDepth {
		*budget = -1
		return false
	}
	if lhs.Kind() == reflect.Interface || lhs.Kind() == reflect.Ptr {
		lhs = directUnwrap(lhs, budget)
	}
	if rhs.Kind() == reflect.Interface || rhs.Kind() == reflect.Ptr {
		rhs = directUnwrap(rhs, budget)
	}
	if *budget < 0 {
		return false
	}
	lhs, rhs = numberValue(lhs), numberValue(rhs)
	if !lhs.IsValid() || !rhs.IsValid() {
		return !lhs.IsValid() && !rhs.IsValid()
	}

	if lf, ok := toFloat(lhs); ok {
		rf, rok := toFloat(rhs)
		return rok && (lf == rf || (math.IsNaN(lf) && math.IsNaN(rf)))
	}

	switch lhs.Kind() {
	case reflect.Slice, reflect.Array:
		if rhs.Kind() != reflect.Slice && rhs.Kind() != reflect.Array {
			return false
		}
		if lhs.Len() != rhs.Len() {
			return false
		}
		if lhs.Kind() == reflect.Slice && rhs.Kind() == reflect.Slice {
			if l, ok := lhs.Interface().([]interface{}); ok {
				if r, ok := rhs.Interface().([]interface{}); ok {
					return directEqualsElements(l, r, budget, depth)
				}
			}
		}
		for i := 0; i < lhs.Len(); i++ {
			if !directEquals(lhs.Index(i), rhs.Index(i), budget, depth+1) {
				return false
			}
		}
		return true
	case reflect.Map:
		if rhs.Kind() != reflect.Map || lhs.Len() != rhs.Len() {
			return false
		}
		iter := lhs.MapRange()
		for iter.Next() {
			key := iter.Key()
			if !key.Type().AssignableTo(rhs.Type().Key()) {
				return false
			}
			rv := rhs.MapIndex(key)
			if !rv.IsValid() || !directEquals(iter.Value(), rv, budget, depth+1) {
				return false
			}
		}
		return true
	}

	if lhs.Kind() != rhs.Kind() {
		return false
	}
	var st = strictState{steps: strictSteps}
	return directStrict(lhs, rhs, budget, &st, depth+1)
}

// strictState is what directStrict remembers across one comparison: how many
// more pointers, interfaces, maps and lists of such values it may enter
// before it remembers the pairs it enters, as reflect.DeepEqual does from the
// start, so a value whose parts are shared costs no more than once each,
// while small values allocate nothing.
type strictState struct {
	steps   int
	visited map[strictVisit]bool
}

type strictVisit struct {
	lhs, rhs uintptr
	typ      reflect.Type
	length   int
}

// seen reports whether the pair, identified by key, was entered before in
// this comparison once the state remembers pairs, and records it otherwise.
// A pair entered before is either still being compared or compared equal,
// as a difference ends the comparison, so it is taken as equal, as
// reflect.DeepEqual takes it. ok is false when the state remembers pairs
// and the pair has no identity (a value without an address reached through
// an unexported field): the tracked path, which copies such values, takes
// over.
func (st *strictState) seen(key strictVisit) (seen bool, ok bool) {
	if st.steps--; st.steps >= 0 {
		return false, true
	}
	if key.lhs == 0 || key.rhs == 0 {
		return false, false
	}
	if st.visited[key] {
		return true, true
	}
	if st.visited == nil {
		st.visited = map[strictVisit]bool{}
	}
	st.visited[key] = true
	return false, true
}

// visit is seen for directStrict: it reports whether the pair needs no more
// work, with equal its result, and spends the budget when the tracked path
// must take over.
func (st *strictState) visit(key strictVisit, budget *int) (done bool, equal bool) {
	var seen, ok = st.seen(key)
	if !ok {
		*budget = -1
		return true, false
	}
	return seen, seen
}

// directStrict is reflect.DeepEqual on the direct path: the same results,
// with the budget and depth of directEquals, so a value it cannot finish
// goes to the tracked path instead of growing the stack.
func directStrict(lhs reflect.Value, rhs reflect.Value, budget *int, st *strictState, depth int) bool {
	if *budget--; *budget < 0 || depth > directDepth {
		*budget = -1
		return false
	}
	if !lhs.IsValid() || !rhs.IsValid() {
		return lhs.IsValid() == rhs.IsValid()
	}
	if lhs.Type() != rhs.Type() {
		return false
	}
	switch lhs.Kind() {
	case reflect.Interface:
		if lhs.IsNil() || rhs.IsNil() {
			return lhs.IsNil() == rhs.IsNil()
		}
		// A struct or array held by value is identified by the interface's
		// data word, as on the tracked path. One no larger than a pointer is
		// stored in the word itself, holds no value that can be shared more
		// than once per path, and is compared without being remembered.
		var lbox, rbox = lhs, rhs
		lhs, rhs = lhs.Elem(), rhs.Elem()
		if k := lhs.Kind(); (k == reflect.Struct || k == reflect.Array) && lhs.Type().Size() > unsafe.Sizeof(uintptr(0)) {
			if done, equal := st.visit(strictVisit{uintptr(boxWord(lbox)), uintptr(boxWord(rbox)), lhs.Type(), -2}, budget); done {
				return equal
			}
		}
		return directStrict(lhs, rhs, budget, st, depth+1)
	case reflect.Ptr:
		if lhs.Pointer() == rhs.Pointer() {
			return true
		}
		if lhs.IsNil() || rhs.IsNil() {
			return false
		}
		if done, equal := st.visit(strictVisit{lhs.Pointer(), rhs.Pointer(), lhs.Type(), -1}, budget); done {
			return equal
		}
		return directStrict(lhs.Elem(), rhs.Elem(), budget, st, depth+1)
	case reflect.Slice:
		if lhs.IsNil() != rhs.IsNil() || lhs.Len() != rhs.Len() {
			return false
		}
		if lhs.Pointer() == rhs.Pointer() {
			return true
		}
		if composite(lhs.Type().Elem().Kind()) {
			if done, equal := st.visit(strictVisit{lhs.Pointer(), rhs.Pointer(), lhs.Type(), lhs.Len()}, budget); done {
				return equal
			}
		}
		fallthrough
	case reflect.Array:
		if !composite(lhs.Type().Elem().Kind()) {
			// Elements of one type that hold no other values, compared in
			// place at one step each.
			var n = lhs.Len()
			if *budget -= n; *budget < 0 {
				*budget = -1
				return false
			}
			return strictLeaves(lhs, rhs, n)
		}
		for i := 0; i < lhs.Len(); i++ {
			if !directStrict(lhs.Index(i), rhs.Index(i), budget, st, depth+1) {
				return false
			}
		}
		return true
	case reflect.Struct:
		for i, n := 0, lhs.NumField(); i < n; i++ {
			if !directStrict(lhs.Field(i), rhs.Field(i), budget, st, depth+1) {
				return false
			}
		}
		return true
	case reflect.Map:
		if lhs.IsNil() != rhs.IsNil() || lhs.Len() != rhs.Len() {
			return false
		}
		if lhs.Pointer() == rhs.Pointer() {
			return true
		}
		if done, equal := st.visit(strictVisit{lhs.Pointer(), rhs.Pointer(), lhs.Type(), -1}, budget); done {
			return equal
		}
		var iter = lhs.MapRange()
		for iter.Next() {
			var rv = rhs.MapIndex(iter.Key())
			if !rv.IsValid() || !directStrict(iter.Value(), rv, budget, st, depth+1) {
				return false
			}
		}
		return true
	}
	return strictLeaf(lhs, rhs)
}

// strictLeaves is strictLeaf on the first n elements of two lists of the same
// type, with the kind switch out of the loop for the common kinds.
func strictLeaves(lhs reflect.Value, rhs reflect.Value, n int) bool {
	switch lhs.Type().Elem().Kind() {
	case reflect.String:
		for i := 0; i < n; i++ {
			if lhs.Index(i).String() != rhs.Index(i).String() {
				return false
			}
		}
	case reflect.Float32, reflect.Float64:
		for i := 0; i < n; i++ {
			if lhs.Index(i).Float() != rhs.Index(i).Float() {
				return false
			}
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		for i := 0; i < n; i++ {
			if lhs.Index(i).Int() != rhs.Index(i).Int() {
				return false
			}
		}
	default:
		for i := 0; i < n; i++ {
			if !strictLeaf(lhs.Index(i), rhs.Index(i)) {
				return false
			}
		}
	}
	return true
}

// strictLeaf is reflect.DeepEqual on two values of the same type that hold
// no other values. It reads them without Interface, so it also works on
// unexported struct fields.
func strictLeaf(lhs reflect.Value, rhs reflect.Value) bool {
	switch lhs.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return lhs.Int() == rhs.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return lhs.Uint() == rhs.Uint()
	case reflect.String:
		return lhs.String() == rhs.String()
	case reflect.Bool:
		return lhs.Bool() == rhs.Bool()
	case reflect.Float32, reflect.Float64:
		return lhs.Float() == rhs.Float()
	case reflect.Complex64, reflect.Complex128:
		return lhs.Complex() == rhs.Complex()
	case reflect.Func:
		return lhs.IsNil() && rhs.IsNil()
	case reflect.Chan, reflect.UnsafePointer:
		return lhs.Pointer() == rhs.Pointer()
	}
	return false
}

// composite reports whether a value of kind k may hold other values.
func composite(k reflect.Kind) bool {
	switch k {
	case reflect.Interface, reflect.Ptr, reflect.Slice, reflect.Array, reflect.Map, reflect.Struct:
		return true
	}
	return false
}

// directEqualsElements is directEquals on the elements of two lists of the
// type audience values decode to.
func directEqualsElements(lhs []interface{}, rhs []interface{}, budget *int, depth int) bool {
	for i := range lhs {
		if !directEquals(reflect.ValueOf(lhs[i]), reflect.ValueOf(rhs[i]), budget, depth+1) {
			return false
		}
	}
	return true
}

// directUnwrap follows pointers and interfaces to the value they hold, one
// step of the budget each; a nil one gives the zero Value.
func directUnwrap(v reflect.Value, budget *int) reflect.Value {
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Ptr {
		if *budget--; *budget < 0 || v.IsNil() {
			return reflect.Value{}
		}
		v = v.Elem()
	}
	return v
}

// A pair is what two unwrapped values are to each other.
type pair int

const (
	pairDecided pair = iota
	pairList
	pairMap
	pairStrict
)

// scalarEquals is directEquals for the tracked path: it compares two
// unwrapped values the same way, and reports when they are two lists or two
// maps of the same length, whose elements decide.
func scalarEquals(lhs reflect.Value, rhs reflect.Value) (bool, pair) {
	if !lhs.IsValid() || !rhs.IsValid() {
		return !lhs.IsValid() && !rhs.IsValid(), pairDecided
	}
	if lf, ok := toFloat(lhs); ok {
		var rf, rok = toFloat(rhs)
		return rok && (lf == rf || (math.IsNaN(lf) && math.IsNaN(rf))), pairDecided
	}
	switch lhs.Kind() {
	case reflect.Slice, reflect.Array:
		if (rhs.Kind() != reflect.Slice && rhs.Kind() != reflect.Array) || lhs.Len() != rhs.Len() {
			return false, pairDecided
		}
		return true, pairList
	case reflect.Map:
		if rhs.Kind() != reflect.Map || lhs.Len() != rhs.Len() {
			return false, pairDecided
		}
		return true, pairMap
	}
	if lhs.Type() != rhs.Type() {
		return false, pairDecided
	}
	if composite(lhs.Kind()) {
		return true, pairStrict
	}
	return strictLeaf(lhs, rhs), pairDecided
}

// mapValue is rhs[key], or false when rhs has no such key or cannot hold it.
func mapValue(rhs reflect.Value, key reflect.Value) (reflect.Value, bool) {
	if !key.Type().AssignableTo(rhs.Type().Key()) {
		return reflect.Value{}, false
	}
	var value = rhs.MapIndex(key)
	return value, value.IsValid()
}

type resolveKey struct {
	address uintptr
	typ     reflect.Type
}

// resolution is what a value leads to through pointers and interfaces, and
// the interface that holds it when no pointer follows that interface.
type resolution struct {
	value, box reflect.Value
}

// resolve follows pointers and interfaces to the value they hold. Every
// pointer on the way resolves once per session, recorded in resolved (which
// it returns, made when nil), so many references to one long chain cost one
// walk. A chain that loops back on itself resolves to the pointer where the
// loop closes, which is not nil.
func resolve(v reflect.Value, resolved map[resolveKey]resolution) (resolution, map[resolveKey]resolution) {
	var r resolution
	var path []resolveKey
	var found bool
	for !found && (v.Kind() == reflect.Interface || v.Kind() == reflect.Ptr) {
		switch {
		case v.IsNil():
			v, r.box = reflect.Value{}, reflect.Value{}
			found = true
		case v.Kind() == reflect.Interface:
			r.box = v
			v = v.Elem()
		default:
			var key = resolveKey{v.Pointer(), v.Type()}
			if known, ok := resolved[key]; ok {
				r, found = known, true
				break
			}
			if resolved == nil {
				resolved = map[resolveKey]resolution{}
			}
			resolved[key] = resolution{value: v}
			path = append(path, key)
			r.box = reflect.Value{}
			v = v.Elem()
		}
	}
	if !found || !v.IsValid() {
		r.value = numberValue(v)
	}
	for _, key := range path {
		resolved[key] = r
	}
	return r, resolved
}

// identity is what the tracked path knows a list or map by, so that meeting
// it again is recognised. Two values with the same identity are the same
// value.
type identity struct {
	space   int8
	address uintptr
	parent  int
	index   int
	key     interface{}
	typ     reflect.Type
	length  int
}

const (
	spaceAddress  int8 = iota // where a slice's or map's data, or an addressable array, lives
	spaceBox                  // an array held in an interface, by the interface's data word
	spaceElement              // an array element of a list with no address, by its list and index
	spaceMapValue             // a map's value, by its map and key
	spaceStrict               // a pointer, slice or map compared as reflect.DeepEqual does
)

// global reports whether an identity means the same value in every
// comparison of a session, so a pair of them can be remembered as unequal.
func (k identity) global() bool {
	return k.address != 0 && (k.space == spaceAddress || k.space == spaceBox || k.space == spaceStrict)
}

// tracked is a pair to compare. lhsParent and rhsParent are the identities
// of the lists or maps it is in, and index or key its place there.
type tracked struct {
	lhs, rhs             reflect.Value
	lhsParent, rhsParent int
	index                int
	key                  interface{}
	inMap, keyValid      bool
	// strict compares the pair as reflect.DeepEqual does; up is the record
	// of the pair of lists, maps or pointers it was found in, -1 for none.
	strict bool
	up     int
	// deep is how many levels below a pair holding a long chain are not
	// worth trying in place (see inPlaceSkip). Each level passes it on, less
	// one; inPlaceSkip counts only levels of the chain, so it runs out by the
	// first level that is not one.
	deep int
}

// record is a pair of lists, maps or pointers the tracked path compares,
// and the record of the pair it was found in.
type record struct {
	lhs, rhs identity
	up       int
}

// tracker walks both values with an explicit stack, so any depth fits. Two
// identities found equal are joined, and a pair already joined is not
// compared again, as union-find deep-equal algorithms do: comparing values
// with cycles or shared parts, however they repeat, takes time close to
// linear in the distinct parts. Joining a pair assumes it is equal; if it is
// not, some pair inside it differs, the walk finds that pair, and the
// result is false.
type tracker struct {
	resolved   map[resolveKey]resolution
	stack      []tracked
	ids        map[identity]int
	parent     []int
	self       map[int]bool
	ordered    bool
	pairs      map[[2]int]bool
	asymmetric bool
	// For orientedEquals: the identities of the two values compared, the
	// lists and maps found inside each identity, and the key type of each
	// non-empty map.
	roots    [2]int
	children [][]int
	keyTypes [][]reflect.Type
	// inPlaceMaps holds the pairs of maps compared in place when keepMaps
	// (see recordKeys); mapsLeftOut says some were compared and not kept.
	inPlaceMaps           []mapPair
	keepMaps, mapsLeftOut bool
	// unequal is the session's failed pairs. records and failAt let a
	// difference mark every pair it was found in as unequal too.
	unequal map[[2]identity]bool
	records []record
	failAt  int
	// limit, when not zero, is how many more pairs run may compare before
	// it stops, unfinished, and returns false; steps is how many it compared,
	// and orderedSteps how many orientedEquals compared again (read by tests).
	limit        int
	steps        int
	orderedSteps int
	// inPlace counts the pairs tried in place, and measured the chains
	// measured (both read by tests); skips holds inPlaceSkip of the chains
	// measured, by their first level (see skip), so many references to one
	// chain measure it once.
	inPlace  int
	skips    map[[2]uintptr]int
	measured int
}

func (t *tracker) run(lhs reflect.Value, rhs reflect.Value, strict bool) bool {
	t.roots = [2]int{-1, -1}
	t.stack = append(t.stack, tracked{lhs: lhs, rhs: rhs, lhsParent: -1, rhsParent: -1, strict: strict, up: -1})
	for len(t.stack) > 0 {
		t.steps++
		if t.limit > 0 {
			if t.limit--; t.limit == 0 {
				// Unfinished, the pairs entered are not known to differ, so
				// none is remembered as unequal.
				return false
			}
		}
		var top = t.stack[len(t.stack)-1]
		t.stack = t.stack[:len(t.stack)-1]
		t.failAt = top.up
		var equal bool
		if top.strict {
			equal = t.strictStep(top)
		} else {
			equal = t.step(top)
		}
		if !equal {
			t.fail()
			return false
		}
	}
	return true
}

// fail remembers, for the rest of the session, every pair of lists, maps or
// pointers the difference just found was in: each of them is unequal too.
func (t *tracker) fail() {
	for at := t.failAt; at >= 0; at = t.records[at].up {
		var rec = t.records[at]
		if rec.lhs.global() && rec.rhs.global() {
			if t.unequal == nil {
				t.unequal = map[[2]identity]bool{}
			}
			t.unequal[[2]identity{rec.lhs, rec.rhs}] = true
		}
	}
}

// knownUnequal reports whether the session already found a pair of lists,
// maps or pointers found in the pair up unequal; fail then marks the pairs
// it was found in.
func (t *tracker) knownUnequal(lhs identity, rhs identity, up int) bool {
	if lhs.global() && rhs.global() && t.unequal[[2]identity{lhs, rhs}] {
		t.failAt = up
		return true
	}
	return false
}

// enter records a pair of lists, maps or pointers found in the pair up, not
// joined before, so a difference found inside it marks it unequal. A pair
// already joined is not recorded: its record would never be used, and
// values with many shared parts would record each reference.
func (t *tracker) enter(lhs identity, rhs identity, up int) int {
	t.records = append(t.records, record{lhs, rhs, up})
	var at = len(t.records) - 1
	t.failAt = at
	return at
}

// inline compares two list elements that hold no other values, after at
// most one interface each, without a step of their own, so a long list of
// scalars costs no stack entry per element. ok is false when the elements
// need a step.
func inline(lhs reflect.Value, rhs reflect.Value, strict bool) (equal bool, ok bool) {
	if strict {
		if lhs.Type() != rhs.Type() {
			return false, true
		}
		if composite(lhs.Kind()) {
			return false, false
		}
		return strictLeaf(lhs, rhs), true
	}
	if lhs.Kind() == reflect.Interface && !lhs.IsNil() {
		lhs = lhs.Elem()
	}
	if rhs.Kind() == reflect.Interface && !rhs.IsNil() {
		rhs = rhs.Elem()
	}
	if lhs.Kind() == reflect.Interface {
		lhs = reflect.Value{}
	} else if composite(lhs.Kind()) {
		return false, false
	}
	if rhs.Kind() == reflect.Interface {
		rhs = reflect.Value{}
	} else if composite(rhs.Kind()) {
		return false, false
	}
	var eq, _ = scalarEquals(numberValue(lhs), numberValue(rhs))
	return eq, true
}

// strictStep compares one pair as reflect.DeepEqual does, pushing what it
// holds. Pointers, slices and maps are joined by identity, as in step, and a
// chain of pointers is followed in place.
func (t *tracker) strictStep(p tracked) bool {
	var lhs, rhs, up = p.lhs, p.rhs, p.up
	for {
		if !lhs.IsValid() || !rhs.IsValid() {
			return lhs.IsValid() == rhs.IsValid()
		}
		lhs, rhs = readable(lhs), readable(rhs)
		if lhs.Type() != rhs.Type() {
			return false
		}
		switch lhs.Kind() {
		case reflect.Interface:
			if lhs.IsNil() || rhs.IsNil() {
				return lhs.IsNil() == rhs.IsNil()
			}
			var lbox, rbox = lhs, rhs
			lhs, rhs = lhs.Elem(), rhs.Elem()
			// A struct or array held by value in an interface has no address,
			// but the interface's data word and its type identify it, as
			// node() does for arrays: shared parts are then compared once.
			// Viewed at that word, its fields are addressable, so readable
			// identifies interfaces in unexported fields too. Like
			// reflect.DeepEqual, two interfaces holding the same word are
			// still compared, as a NaN or a func is not equal to itself.
			if lhs.Type() == rhs.Type() && (lhs.Kind() == reflect.Struct || lhs.Kind() == reflect.Array) {
				if lw, rw := boxWord(lbox), boxWord(rbox); lw != nil && rw != nil {
					var at, fresh = t.boxEnter(uintptr(lw), uintptr(rw), lhs.Type(), up)
					if !fresh {
						return at == -2
					}
					up = at
					lhs, rhs = reflect.NewAt(lhs.Type(), lw).Elem(), reflect.NewAt(rhs.Type(), rw).Elem()
				}
			}
			continue
		case reflect.Ptr:
			if lhs.Pointer() == rhs.Pointer() {
				return true
			}
			var at, fresh = t.strictEnter(lhs, rhs, -1, up)
			if !fresh {
				return at == -2
			}
			lhs, rhs, up = lhs.Elem(), rhs.Elem(), at
			continue
		case reflect.Slice, reflect.Map:
			if lhs.IsNil() != rhs.IsNil() || lhs.Len() != rhs.Len() {
				return false
			}
			if lhs.Pointer() == rhs.Pointer() {
				return true
			}
			var length = -1
			if lhs.Kind() == reflect.Slice {
				length = lhs.Len()
			}
			var at, fresh = t.strictEnter(lhs, rhs, length, up)
			if !fresh {
				return at == -2
			}
			up = at
		}
		break
	}
	if kind := lhs.Kind(); kind == reflect.Struct || kind == reflect.Array {
		lhs, rhs = addressable(lhs), addressable(rhs)
	}
	switch lhs.Kind() {
	case reflect.Slice, reflect.Array:
		for i := lhs.Len() - 1; i >= 0; i-- {
			if !t.pushElement(lhs.Index(i), rhs.Index(i), true, up) {
				return false
			}
		}
		return true
	case reflect.Struct:
		for i := lhs.NumField() - 1; i >= 0; i-- {
			if !t.pushElement(lhs.Field(i), rhs.Field(i), true, up) {
				return false
			}
		}
		return true
	case reflect.Map:
		var iter = lhs.MapRange()
		for iter.Next() {
			var rv = rhs.MapIndex(iter.Key())
			if !rv.IsValid() || !t.pushElement(iter.Value(), rv, true, up) {
				return false
			}
		}
		return true
	}
	return strictLeaf(lhs, rhs)
}

// addressable is v, or an addressable copy of it when v has no address and
// can be read, so boxWord identifies the interfaces it holds, also in
// unexported fields. Each operand is copied on its own: one with an address
// does not leave the other's interfaces without an identity.
func addressable(v reflect.Value) reflect.Value {
	if v.CanAddr() || !v.CanInterface() {
		return v
	}
	var c = reflect.New(v.Type()).Elem()
	c.Set(v)
	return c
}

// strictEnter joins a pair of pointers, slices or maps by identity. fresh is
// false when the pair needs no more work: at is -2 when it was already
// joined (equal so far), and the failing record when the session found it
// unequal.
func (t *tracker) strictEnter(lhs reflect.Value, rhs reflect.Value, length int, up int) (at int, fresh bool) {
	var lkey = identity{space: spaceStrict, address: lhs.Pointer(), typ: lhs.Type(), length: length}
	var rkey = identity{space: spaceStrict, address: rhs.Pointer(), typ: rhs.Type(), length: length}
	if t.knownUnequal(lkey, rkey, up) {
		return -1, false
	}
	if t.joinedStrict(t.strictID(lkey), t.strictID(rkey)) {
		return -2, false
	}
	return t.enter(lkey, rkey, up), true
}

// readable is v, readable with Interface also when it was reached through an
// unexported field, so the interfaces and maps below it get an identity.
func readable(v reflect.Value) reflect.Value {
	if v.CanAddr() && !v.CanInterface() {
		return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
	}
	return v
}

// boxWord is the data word of the interface box when it points to the value
// it holds, nil when the value is stored in the word itself (a value no
// larger than a pointer), which then has no identity of its own, or when the
// box can be neither addressed nor read.
func boxWord(box reflect.Value) unsafe.Pointer {
	if box.Elem().Type().Size() <= unsafe.Sizeof(uintptr(0)) {
		return nil
	}
	if box.CanAddr() {
		return (*[2]unsafe.Pointer)(unsafe.Pointer(box.UnsafeAddr()))[1]
	}
	if !box.CanInterface() {
		return nil
	}
	var boxed = box.Interface()
	return (*[2]unsafe.Pointer)(unsafe.Pointer(&boxed))[1]
}

// boxEnter is strictEnter for a struct or array held by value in an
// interface, identified by the interface's data word and its type.
func (t *tracker) boxEnter(lhs uintptr, rhs uintptr, typ reflect.Type, up int) (at int, fresh bool) {
	var lkey = identity{space: spaceBox, address: lhs, typ: typ, length: -2}
	var rkey = identity{space: spaceBox, address: rhs, typ: typ, length: -2}
	if t.knownUnequal(lkey, rkey, up) {
		return -1, false
	}
	if t.joinedStrict(t.strictID(lkey), t.strictID(rkey)) {
		return -2, false
	}
	return t.enter(lkey, rkey, up), true
}

func (t *tracker) strictID(key identity) int {
	if id, ok := t.ids[key]; ok {
		return id
	}
	if t.ids == nil {
		t.ids = map[identity]int{}
	}
	var id = t.fresh()
	t.ids[key] = id
	return id
}

// pushElement compares a pair inline when it can, and pushes it otherwise;
// it reports false on an inline difference.
func (t *tracker) pushElement(lhs reflect.Value, rhs reflect.Value, strict bool, up int) bool {
	if equal, ok := inline(lhs, rhs, strict); ok {
		return equal
	}
	t.stack = append(t.stack, tracked{lhs: lhs, rhs: rhs, lhsParent: -1, rhsParent: -1, strict: strict, up: up})
	return true
}

// step compares one pair, pushing its elements when they decide.
func (t *tracker) step(p tracked) bool {
	var l, r resolution
	l, t.resolved = resolve(p.lhs, t.resolved)
	r, t.resolved = resolve(p.rhs, t.resolved)
	var lhs, rhs = l.value, r.value
	var equal, kind = scalarEquals(lhs, rhs)
	if kind == pairDecided {
		return equal
	}
	if kind == pairStrict {
		return t.strictStep(tracked{lhs: lhs, rhs: rhs, strict: true, up: p.up})
	}
	var lid, lkey = t.node(lhs, l.box, p.lhs, p.lhsParent, p)
	var rid, rkey = t.node(rhs, r.box, p.rhs, p.rhsParent, p)
	if p.lhsParent < 0 {
		t.roots = [2]int{lid, rid}
	} else {
		t.children[p.lhsParent] = append(t.children[p.lhsParent], lid)
		t.children[p.rhsParent] = append(t.children[p.rhsParent], rid)
	}
	if t.knownUnequal(lkey, rkey, p.up) {
		return false
	}
	if t.joined(lid, rid) {
		return true
	}
	var at = t.enter(lkey, rkey, p.up)
	if kind == pairList {
		if lhs.Kind() == reflect.Slice && rhs.Kind() == reflect.Slice {
			if l, ok := lhs.Interface().([]interface{}); ok {
				if r, ok := rhs.Interface().([]interface{}); ok {
					return t.pushElements(l, r, lid, rid, at, p.deep-1)
				}
			}
		}
		for i := lhs.Len() - 1; i >= 0; i-- {
			var le, re = lhs.Index(i), rhs.Index(i)
			if equal, ok := inline(le, re, false); ok {
				if !equal {
					return false
				}
				continue
			}
			t.stack = append(t.stack, tracked{lhs: le, rhs: re, lhsParent: lid, rhsParent: rid, index: i, up: at})
		}
		return true
	}
	if lhs.Type().Key() != rhs.Type().Key() {
		t.asymmetric = true
	}
	var deep = p.deep - 1
	var iter = lhs.MapRange()
	for iter.Next() {
		var rv, ok = mapValue(rhs, iter.Key())
		if !ok {
			return false
		}
		var lv = iter.Value()
		// A small decoded-JSON value of an object is compared in place, as
		// pushElements does for list elements; any other value takes a step
		// at once, without the direct retry, so maps of cycles cost no more.
		var deep = deep
		if deep < 0 && lv.Kind() == reflect.Interface && rv.Kind() == reflect.Interface && lv.CanInterface() && rv.CanInterface() {
			t.inPlace++
			var budget = leafListLength
			var keys = mapKeys{keep: t.keepMaps}
			var equal = jsonEqualsKeys(lv.Interface(), rv.Interface(), &budget, &keys)
			if budget >= 0 {
				t.recordKeys(lid, rid, keys)
				if !equal {
					return false
				}
				continue
			}
			deep = t.skip(lv.Interface())
		}
		var next = tracked{lhs: lv, rhs: rv, lhsParent: lid, rhsParent: rid, inMap: true, up: at, deep: deep}
		if k := iter.Key(); k.CanInterface() {
			next.key, next.keyValid = k.Interface(), true
		}
		t.stack = append(t.stack, next)
	}
	return true
}

// pushElements is step's loop over two lists of the type audience values
// decode to: a small element pair is compared in place (see leafEquals), and
// only the others are pushed. While deep >= 0, the list is a level of a
// chain too long to compare in place: its leaves are compared at once and
// its other value is pushed without trying.
func (t *tracker) pushElements(lhs []interface{}, rhs []interface{}, lid int, rid int, at int, deep int) bool {
	for i := len(lhs) - 1; i >= 0; i-- {
		var le, re = lhs[i], rhs[i]
		var elementDeep = deep
		if deep >= 0 && leaf(le) && leaf(re) {
			// A leaf beside the value continuing a chain.
			var budget = 2
			if !directEquals(reflect.ValueOf(le), reflect.ValueOf(re), &budget, 0) {
				return false
			}
			continue
		}
		if deep < 0 {
			t.inPlace++
			var keys = mapKeys{keep: t.keepMaps}
			var equal, ok = leafEqualsKeys(le, re, &keys)
			if ok {
				t.recordKeys(lid, rid, keys)
				if !equal {
					return false
				}
				continue
			}
			elementDeep = t.skip(le)
		}
		t.stack = append(t.stack, tracked{lhs: reflect.ValueOf(lhs).Index(i), rhs: reflect.ValueOf(rhs).Index(i),
			lhsParent: lid, rhsParent: rid, index: i, up: at, deep: elementDeep})
	}
	return true
}

// leaf reports whether v, an element of an audience list, holds no other
// values.
func leaf(v interface{}) bool {
	switch v.(type) {
	case nil, string, float64, bool, int, int64, json.Number:
		return true
	}
	return false
}

// leafEquals compares two elements of lists of the type audience values
// decode to in place when they are small: values JSON decodes to with at
// most leafListLength values between them, or other values directEquals
// settles within directInline steps. A small pair cannot be part of a cycle
// or share parts that matter, so it needs no identity, and a long list of
// them costs no memory per element. ok is false when the elements need a
// step.
func leafEquals(lhs interface{}, rhs interface{}) (equal bool, ok bool) {
	var keys mapKeys
	return leafEqualsKeys(lhs, rhs, &keys)
}

// mapKeys collects the pairs of maps compared in place, which the tracked
// path keeps so orientedEquals can give them identities like the maps it
// tracks (see recordKeys).
type mapKeys struct {
	pairs []mapPair
	// keep keeps the pairs; otherwise any and mixed only say whether there
	// were pairs, and pairs of different key types.
	keep, any, mixed bool
}

// mapPair is a pair of maps compared in place: their addresses and types,
// and the pair of lists or maps they were found in.
type mapPair struct {
	lhs, rhs         uintptr
	lhsType, rhsType reflect.Type
	nonEmpty         bool
	lid, rid         int
}

func (k *mapKeys) add(lhs reflect.Value, rhs reflect.Value) {
	if lhs.Type().Key() != rhs.Type().Key() {
		k.mixed = true
	}
	if !k.keep {
		k.any = true
		return
	}
	k.pairs = append(k.pairs, mapPair{lhs: lhs.Pointer(), rhs: rhs.Pointer(), lhsType: lhs.Type(), rhsType: rhs.Type(), nonEmpty: lhs.Len() > 0})
}

// leafEqualsKeys is leafEquals, also collecting in keys the key types of the
// maps it compares in place.
func leafEqualsKeys(lhs interface{}, rhs interface{}, keys *mapKeys) (equal bool, ok bool) {
	var budget = leafListLength
	if equal = jsonEqualsKeys(lhs, rhs, &budget, keys); budget >= 0 {
		return equal, true
	}
	// Any other small pair, such as a pointer to a short list or an object
	// holding a typed list, is compared as directEquals does within
	// directInline steps; a larger one takes a step. The maps of the attempt
	// that gave up are not the ones compared.
	*keys = mapKeys{keep: keys.keep}
	budget = directInline
	equal = directEqualsKeys(reflect.ValueOf(lhs), reflect.ValueOf(rhs), &budget, keys)
	return equal, budget >= 0
}

// directEqualsKeys is directEquals, also collecting in keys the key types of
// the maps it compares. It
// spends at most budget steps and sets the budget below zero when that is
// not enough, as directEquals does.
func directEqualsKeys(lhs reflect.Value, rhs reflect.Value, budget *int, keys *mapKeys) bool {
	if *budget--; *budget < 0 {
		return false
	}
	lhs, rhs = numberValue(directUnwrap(lhs, budget)), numberValue(directUnwrap(rhs, budget))
	if *budget < 0 {
		return false
	}
	switch {
	case lhs.Kind() == reflect.Map && rhs.Kind() == reflect.Map:
		keys.add(lhs, rhs)
		if lhs.Len() != rhs.Len() {
			return false
		}
		var iter = lhs.MapRange()
		for iter.Next() {
			if !iter.Key().Type().AssignableTo(rhs.Type().Key()) {
				return false
			}
			var rv = rhs.MapIndex(iter.Key())
			if !rv.IsValid() || !directEqualsKeys(iter.Value(), rv, budget, keys) {
				return false
			}
		}
		return true
	case (lhs.Kind() == reflect.Slice || lhs.Kind() == reflect.Array) && (rhs.Kind() == reflect.Slice || rhs.Kind() == reflect.Array):
		if lhs.Len() != rhs.Len() {
			return false
		}
		for i := 0; i < lhs.Len(); i++ {
			if !directEqualsKeys(lhs.Index(i), rhs.Index(i), budget, keys) {
				return false
			}
		}
		return true
	}
	return directEquals(lhs, rhs, budget, 0)
}

// skip is inPlaceSkip(v), measured once per chain head in this comparison:
// a list by its array and length (a shorter slice of the same array is
// another list), an object by its map.
func (t *tracker) skip(v interface{}) int {
	var key [2]uintptr
	switch l := v.(type) {
	case []interface{}:
		if len(l) > 0 {
			key = [2]uintptr{reflect.ValueOf(l).Pointer(), uintptr(len(l))}
		}
	case map[string]interface{}:
		key = [2]uintptr{reflect.ValueOf(l).Pointer(), 0}
	default:
		return -1
	}
	var address = key[0]
	if skip, ok := t.skips[key]; ok && address != 0 {
		return skip
	}
	t.measured++
	var skip = inPlaceSkip(v)
	if address != 0 {
		if t.skips == nil {
			t.skips = map[[2]uintptr]int{}
		}
		t.skips[key] = skip
	}
	return skip
}

// inPlaceSkip is, for a value too large to compare in place, how many
// levels below it are not worth trying in place either, or -1 for a value
// that is not a chain. A chain is a list or object all of whose values but
// one are leaves, the one being the next level. Its levels are tried in
// place again from the first whose rest of the chain, including the value
// it ends in, fits the in-place budget as jsonEquals counts it; an end that
// is not JSON or too large to count fits nothing. A chain is followed for
// at most chainCount levels, so a longer one is counted once every
// chainCount levels or so.
func inPlaceSkip(v interface{}) int {
	// The costs of the last leafListLength levels: each costs at least one,
	// so the walk back below stops within them.
	var costs [leafListLength]int
	var n = 0
	var ends bool
	for n < chainCount {
		var next, leaves, ok = chainNext(v)
		if !ok {
			// A last level holding only leaves ends the chain.
			ends = leaves > 0 && isLevel(v)
			break
		}
		costs[n%leafListLength] = 1 + leaves
		v = next
		n++
	}
	if n == 0 {
		return -1
	}
	var rest = leafListLength + 1
	switch {
	case n == chainCount:
	case ends:
		rest = 1 + chainLeaves(v)
	default:
		var budget = leafListLength
		if jsonEquals(v, v, &budget); budget >= 0 {
			rest = leafListLength - budget
		}
	}
	var first = n
	for first > 0 && rest+costs[(first-1)%leafListLength] <= leafListLength {
		first--
		rest += costs[first%leafListLength]
	}
	return first - 1
}

// chainNext is the one value of v that is not a leaf, and how many leaves v
// holds besides, when v is a list or object of at most chainWidth values all
// of whose others are leaves.
func chainNext(v interface{}) (next interface{}, leaves int, ok bool) {
	var take = func(e interface{}) bool {
		if leaf(e) {
			leaves++
			return true
		}
		if ok {
			return false
		}
		next, ok = e, true
		return true
	}
	switch l := v.(type) {
	case []interface{}:
		if len(l) > chainWidth {
			return nil, 0, false
		}
		for _, e := range l {
			if !take(e) {
				return nil, 0, false
			}
		}
	case map[string]interface{}:
		if len(l) > chainWidth {
			return nil, 0, false
		}
		for _, e := range l {
			if !take(e) {
				return nil, 0, false
			}
		}
	}
	if !ok {
		next = nil
	}
	return next, leaves, ok
}

// isLevel reports whether v is a list or object of at most chainWidth values.
func isLevel(v interface{}) bool {
	switch l := v.(type) {
	case []interface{}:
		return len(l) <= chainWidth
	case map[string]interface{}:
		return len(l) <= chainWidth
	}
	return false
}

// chainLeaves is how many values v, a level of leaves, holds.
func chainLeaves(v interface{}) int {
	switch l := v.(type) {
	case []interface{}:
		return len(l)
	case map[string]interface{}:
		return len(l)
	}
	return 0
}

// chainWidth is the most values a level of a chain holds, and chainCount
// the longest chain inPlaceSkip follows.
const (
	chainWidth = 4
	chainCount = 1 << 12
)

// directInline is the most steps leafEquals spends on a pair of other values
// before it takes a step.
const directInline = 16

// jsonEquals is directEquals on values JSON decodes to, one step of the
// budget per value; it sets the budget below zero, and its result is then
// meaningless, on any other value or when the budget runs out.
func jsonEquals(lhs interface{}, rhs interface{}, budget *int) bool {
	var keys mapKeys
	return jsonEqualsKeys(lhs, rhs, budget, &keys)
}

// jsonEqualsKeys is jsonEquals, also collecting in keys the key type of the
// objects it compares.
func jsonEqualsKeys(lhs interface{}, rhs interface{}, budget *int, keys *mapKeys) bool {
	if *budget--; *budget < 0 {
		return false
	}
	if leaf(lhs) && leaf(rhs) {
		var steps = 2
		return directEquals(reflect.ValueOf(lhs), reflect.ValueOf(rhs), &steps, 0)
	}
	switch l := lhs.(type) {
	case []interface{}:
		var r, ok = rhs.([]interface{})
		if !ok || len(l) != len(r) {
			*budget = -1
			return false
		}
		for i := range l {
			if !jsonEqualsKeys(l[i], r[i], budget, keys) {
				return false
			}
		}
		return true
	case map[string]interface{}:
		var r, ok = rhs.(map[string]interface{})
		if !ok || len(l) != len(r) {
			*budget = -1
			return false
		}
		keys.add(reflect.ValueOf(l), reflect.ValueOf(r))
		for k, lv := range l {
			var rv, found = r[k]
			if !found {
				*budget = -1
				return false
			}
			if !jsonEqualsKeys(lv, rv, budget, keys) {
				return false
			}
		}
		return true
	}
	*budget = -1
	return false
}

// leafListLength is the most values leafEquals compares in place.
const leafListLength = 64

// node is the identity of the list or map v, reached from source; box is
// the interface that holds v, and parent the identity of the list or map
// source is in.
func (t *tracker) node(v reflect.Value, box reflect.Value, source reflect.Value, parent int, p tracked) (int, identity) {
	var key = identity{typ: v.Type(), length: -1}
	if v.Kind() != reflect.Map {
		key.length = v.Len()
	}
	var indirect = source.Kind() == reflect.Interface || source.Kind() == reflect.Ptr
	switch {
	case v.Kind() != reflect.Array:
		key.space, key.address = spaceAddress, v.Pointer()
		if key.address == 0 {
			return t.fresh(), identity{}
		}
	case v.CanAddr():
		key.space, key.address = spaceAddress, v.UnsafeAddr()
	case box.IsValid() && box.CanInterface():
		// The interface holds an immutable copy of the array, or the array
		// itself when it fits in the word: a word and a type always mean
		// the same value.
		var boxed = box.Interface()
		key.space, key.address = spaceBox, uintptr((*[2]unsafe.Pointer)(unsafe.Pointer(&boxed))[1])
	case indirect || parent < 0:
		return t.fresh(), identity{}
	case p.inMap:
		if !p.keyValid {
			return t.fresh(), identity{}
		}
		key.space, key.parent, key.key = spaceMapValue, parent, p.key
	default:
		key.space, key.parent, key.index = spaceElement, parent, p.index
	}
	if id, ok := t.ids[key]; ok {
		return id, key
	}
	if t.ids == nil {
		t.ids = map[identity]int{}
	}
	var id = t.fresh()
	t.ids[key] = id
	if v.Kind() == reflect.Map && v.Len() > 0 {
		t.keyTypes[id] = appendType(t.keyTypes[id], v.Type().Key())
	}
	return id, key
}

// recordKeys keeps the pairs of maps compared in place inside the pair lid
// and rid when the walk keeps them, and notes otherwise that some were left
// out. Only orientedEquals needs them, to group them with the maps the walk
// tracks; a pair of different key types makes the walk asymmetric.
func (t *tracker) recordKeys(lid int, rid int, keys mapKeys) {
	t.asymmetric = t.asymmetric || keys.mixed
	t.mapsLeftOut = t.mapsLeftOut || keys.any
	for _, pair := range keys.pairs {
		pair.lid, pair.rid = lid, rid
		t.inPlaceMaps = append(t.inPlaceMaps, pair)
	}
}

// addInPlaceMaps gives the maps compared in place identities, as node does
// for the maps the walk tracks, joined pair by pair, below the pair they
// were found in, with their key types: orientedEquals then checks them in
// their groups with the other maps they were found equal to.
func (t *tracker) addInPlaceMaps() {
	for _, pair := range t.inPlaceMaps {
		var l = t.mapID(pair.lhs, pair.lhsType, pair.nonEmpty)
		var r = t.mapID(pair.rhs, pair.rhsType, pair.nonEmpty)
		t.children[pair.lid] = append(t.children[pair.lid], l)
		t.children[pair.rid] = append(t.children[pair.rid], r)
		t.joined(l, r)
	}
	t.inPlaceMaps = nil
}

// mapID is the identity node gives the map at address of type typ.
func (t *tracker) mapID(address uintptr, typ reflect.Type, nonEmpty bool) int {
	var key = identity{space: spaceAddress, address: address, typ: typ, length: -1}
	if id, ok := t.ids[key]; ok {
		return id
	}
	if t.ids == nil {
		t.ids = map[identity]int{}
	}
	var id = t.fresh()
	t.ids[key] = id
	if nonEmpty {
		t.keyTypes[id] = []reflect.Type{typ.Key()}
	}
	return id
}

func (t *tracker) fresh() int {
	var id = len(t.parent)
	t.parent = append(t.parent, id)
	t.children = append(t.children, nil)
	t.keyTypes = append(t.keyTypes, nil)
	return id
}

func (t *tracker) find(id int) int {
	for t.parent[id] != id {
		t.parent[id] = t.parent[t.parent[id]]
		id = t.parent[id]
	}
	return id
}

// joinedStrict is joined for a pair compared as reflect.DeepEqual does,
// also in the ordered walk: such a pair requires identical types, maps
// included, so no key type direction depends on the order it is met in, and
// joining it by transitivity keeps a cycle of structs linear.
func (t *tracker) joinedStrict(l int, r int) bool {
	var ordered = t.ordered
	t.ordered = false
	var joined = t.joined(l, r)
	t.ordered = ordered
	return joined
}

// joined reports whether l and r were already joined, joining them if not.
func (t *tracker) joined(l int, r int) bool {
	if t.ordered {
		var key = [2]int{l, r}
		if t.pairs[key] {
			return true
		}
		if t.pairs == nil {
			t.pairs = map[[2]int]bool{}
		}
		t.pairs[key] = true
		return false
	}
	if l == r {
		if t.self[l] {
			return true
		}
		if t.self == nil {
			t.self = map[int]bool{}
		}
		t.self[l] = true
		return false
	}
	var lr, rr = t.find(l), t.find(r)
	if lr == rr {
		return true
	}
	t.parent[lr] = rr
	return false
}
