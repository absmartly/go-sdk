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
		if reflect.DeepEqual(lhs.Interface(), rhs.Interface()) {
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
	sessionBudget = 1 << 21
	directDepth   = 1 << 12
)

// session is the state of one Compare, or of the comparisons the in operator
// makes between its needle and each element of a list.
type session struct {
	budget   int
	resolved map[resolveKey]resolution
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
	var equal bool
	equal, s.resolved = trackedEquals(lhs, rhs, s.resolved)
	return equal
}

// trackedEquals is deepEquals on the tracked path. resolved is the
// session's pointer resolutions, shared with its other comparisons, and
// returned with the ones this comparison adds.
func trackedEquals(lhs reflect.Value, rhs reflect.Value, resolved map[resolveKey]resolution) (bool, map[resolveKey]resolution) {
	var t = tracker{resolved: resolved}
	var equal = t.run(lhs, rhs)
	if equal && t.asymmetric {
		equal = t.orientedEquals(lhs, rhs)
	}
	return equal, t.resolved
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
// reached from the right one. That check is linear. When it fails, an acyclic
// value is compared again pair by pair, which costs no more than v1.4.0's
// own walk; a cyclic one is unequal, as v1.4.0 never found a cyclic value
// equal (it either found a difference or overflowed the stack).
func (t *tracker) orientedEquals(lhs reflect.Value, rhs reflect.Value) bool {
	var lreach, lcyclic = t.reach(t.roots[0])
	var rreach, rcyclic = t.reach(t.roots[1])
	type keyTypes struct{ lhs, rhs []reflect.Type }
	var groups = map[int]*keyTypes{}
	for id, key := range t.keyTypes {
		if key == nil || (!lreach[id] && !rreach[id]) {
			continue
		}
		var root = t.find(id)
		var g = groups[root]
		if g == nil {
			g = &keyTypes{}
			groups[root] = g
		}
		if lreach[id] {
			g.lhs = appendType(g.lhs, key)
		}
		if rreach[id] {
			g.rhs = appendType(g.rhs, key)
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
	if lcyclic || rcyclic {
		return false
	}
	var exact = tracker{resolved: t.resolved, ordered: true}
	var equal = exact.run(lhs, rhs)
	t.resolved = exact.resolved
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
	return reflect.DeepEqual(lhs.Interface(), rhs.Interface())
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
	pairDecided pair = iota // equal or not, without looking inside
	pairList                // two lists of the same length
	pairMap                 // two maps of the same length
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
	return lhs.Kind() == rhs.Kind() && reflect.DeepEqual(lhs.Interface(), rhs.Interface()), pairDecided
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
)

// tracked is a pair to compare. lhsParent and rhsParent are the identities
// of the lists or maps it is in, and index or key its place there.
type tracked struct {
	lhs, rhs             reflect.Value
	lhsParent, rhsParent int
	index                int
	key                  interface{}
	inMap, keyValid      bool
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
	keyTypes []reflect.Type
}

func (t *tracker) run(lhs reflect.Value, rhs reflect.Value) bool {
	t.roots = [2]int{-1, -1}
	t.stack = append(t.stack, tracked{lhs: lhs, rhs: rhs, lhsParent: -1, rhsParent: -1})
	for len(t.stack) > 0 {
		var top = t.stack[len(t.stack)-1]
		t.stack = t.stack[:len(t.stack)-1]
		if !t.step(top) {
			return false
		}
	}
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
	var lid, rid = t.node(lhs, l.box, p.lhs, p.lhsParent, p), t.node(rhs, r.box, p.rhs, p.rhsParent, p)
	if p.lhsParent < 0 {
		t.roots = [2]int{lid, rid}
	} else {
		t.children[p.lhsParent] = append(t.children[p.lhsParent], lid)
		t.children[p.rhsParent] = append(t.children[p.rhsParent], rid)
	}
	if t.joined(lid, rid) {
		return true
	}
	if kind == pairList {
		for i := lhs.Len() - 1; i >= 0; i-- {
			t.stack = append(t.stack, tracked{lhs: lhs.Index(i), rhs: rhs.Index(i), lhsParent: lid, rhsParent: rid, index: i})
		}
		return true
	}
	if lhs.Type().Key() != rhs.Type().Key() {
		t.asymmetric = true
	}
	var iter = lhs.MapRange()
	for iter.Next() {
		var rv, ok = mapValue(rhs, iter.Key())
		if !ok {
			return false
		}
		var next = tracked{lhs: iter.Value(), rhs: rv, lhsParent: lid, rhsParent: rid, inMap: true}
		if k := iter.Key(); k.CanInterface() {
			next.key, next.keyValid = k.Interface(), true
		}
		t.stack = append(t.stack, next)
	}
	return true
}

// node is the identity of the list or map v, reached from source; box is
// the interface that holds v, and parent the identity of the list or map
// source is in.
func (t *tracker) node(v reflect.Value, box reflect.Value, source reflect.Value, parent int, p tracked) int {
	var key = identity{typ: v.Type(), length: -1}
	if v.Kind() != reflect.Map {
		key.length = v.Len()
	}
	var indirect = source.Kind() == reflect.Interface || source.Kind() == reflect.Ptr
	switch {
	case v.Kind() != reflect.Array:
		key.space, key.address = spaceAddress, v.Pointer()
		if key.address == 0 {
			return t.fresh()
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
		return t.fresh()
	case p.inMap:
		if !p.keyValid {
			return t.fresh()
		}
		key.space, key.parent, key.key = spaceMapValue, parent, p.key
	default:
		key.space, key.parent, key.index = spaceElement, parent, p.index
	}
	if id, ok := t.ids[key]; ok {
		return id
	}
	if t.ids == nil {
		t.ids = map[identity]int{}
	}
	var id = t.fresh()
	t.ids[key] = id
	if v.Kind() == reflect.Map && v.Len() > 0 {
		t.keyTypes[id] = v.Type().Key()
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

// joined reports whether l and r were already joined, joining them if not.
// A value is compared with itself once.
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
