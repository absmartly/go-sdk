package eval

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unsafe"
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

	if isCollection(lhs) && isCollection(rhs) {
		if deepEquals(lhs, rhs) {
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

// maxDepth is how many pointers or interfaces unwrap follows before it
// starts checking for a chain that loops back on itself.
const maxDepth = 64

// unwrap follows pointers and interfaces to the value they hold. A nil one
// gives the zero Value. A chain that loops back on itself (a pointer to
// itself) gives the pointer at which the loop is found, so it is not taken
// for nil.
func unwrap(v reflect.Value) reflect.Value {
	return unwrapMemo(v, nil)
}

// unwrapMemo shares resolved pointer chains within one comparison. Entries
// are installed while following a chain, so a cycle returns its pointer,
// rather than being mistaken for nil.
func unwrapMemo(v reflect.Value, memo *map[reflect.Value]reflect.Value) reflect.Value {
	var path []reflect.Value
	var local map[reflect.Value]reflect.Value
	for depth := 0; v.IsValid() && (v.Kind() == reflect.Interface || v.Kind() == reflect.Ptr); depth++ {
		if v.IsNil() {
			v = reflect.Value{}
			break
		}
		if v.Kind() == reflect.Ptr && (memo != nil || depth >= maxDepth) {
			if memo == nil {
				memo = &local
			}
			if *memo == nil {
				*memo = make(map[reflect.Value]reflect.Value)
			}
			if resolved, ok := (*memo)[v]; ok {
				v = resolved
				break
			}
			(*memo)[v] = v
			path = append(path, v)
		}
		v = v.Elem()
	}
	for _, pointer := range path {
		(*memo)[pointer] = v
	}
	return v
}

func isCollection(v reflect.Value) bool {
	v = unwrap(v)
	return v.IsValid() && (v.Kind() == reflect.Slice || v.Kind() == reflect.Array || v.Kind() == reflect.Map)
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

// visit is a pair of pointers, slices, maps or arrays being compared, as
// reflect.DeepEqual records them.
type visit struct {
	lhs, rhs         uintptr
	length           int
	lhsType, rhsType reflect.Type
}

// deepEquals records the pairs it compares once a comparison is trackDepth
// deep or has taken trackSteps steps. Smaller comparisons, all ordinary
// audience values, record nothing and so allocate nothing.
const (
	trackDepth = 8
	trackSteps = 256
)

// comparison is the state of one deepEquals call.
type comparison struct {
	depth     int
	steps     int
	visited   map[visit]bool
	resolved  map[reflect.Value]reflect.Value
	addresses map[reflect.Value]uintptr
}

func (c *comparison) tracking() bool {
	return c.depth >= trackDepth || c.steps >= trackSteps
}

// seen reports whether the pair v was already compared, recording it if not.
// A pair compared again is either a cycle, or shared data whose first
// comparison decides the result, so it counts as equal: this ends cyclic
// values and keeps shared ones linear.
func (c *comparison) seen(v visit) bool {
	if v.lhs == 0 || v.rhs == 0 {
		return false
	}
	if c.visited == nil {
		c.visited = map[visit]bool{}
	} else if c.visited[v] {
		return true
	}
	c.visited[v] = true
	return false
}

func deepEquals(lhs reflect.Value, rhs reflect.Value) bool {
	var budget = 32
	var equal = compareSmall(lhs, rhs, &budget)
	if budget >= 0 {
		return equal
	}
	return deepEqualsVisited(lhs, rhs, 0, 0, &comparison{})
}

// compareSmall needs no identity bookkeeping. Each descent or indirection
// spends a step; exhaustion restarts the comparison with cycle tracking.
func compareSmall(lhs, rhs reflect.Value, budget *int) bool {
	*budget--
	if *budget < 0 {
		return false
	}
	lhs = numberValue(unwrapSmall(lhs, budget))
	rhs = numberValue(unwrapSmall(rhs, budget))
	if *budget < 0 {
		return false
	}
	if !lhs.IsValid() || !rhs.IsValid() {
		return !lhs.IsValid() && !rhs.IsValid()
	}
	if lf, ok := toFloat(lhs); ok {
		rf, rok := toFloat(rhs)
		return rok && (lf == rf || (math.IsNaN(lf) && math.IsNaN(rf)))
	}
	switch lhs.Kind() {
	case reflect.Slice, reflect.Array:
		if (rhs.Kind() != reflect.Slice && rhs.Kind() != reflect.Array) || lhs.Len() != rhs.Len() {
			return false
		}
		for i := 0; i < lhs.Len(); i++ {
			if !compareSmall(lhs.Index(i), rhs.Index(i), budget) {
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
			if !rv.IsValid() || !compareSmall(iter.Value(), rv, budget) {
				return false
			}
		}
		return true
	}
	return lhs.Kind() == rhs.Kind() && reflect.DeepEqual(lhs.Interface(), rhs.Interface())
}

func unwrapSmall(v reflect.Value, budget *int) reflect.Value {
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Ptr {
		*budget--
		if *budget < 0 || v.IsNil() {
			return reflect.Value{}
		}
		v = v.Elem()
	}
	return v
}

// address is where the slice, map or array v, reached from source through
// pointers and interfaces, lives; 0 when that is unknown. at is where source
// itself lives when it is an array element of a known address, else 0.
//
// An array held by value in an interface is identified by the interface's
// data word, which every copy of that interface value shares. The word points
// to the array when the array is larger than a pointer; a smaller one may be
// stored in the word itself, so it gets no address that way.
func address(v reflect.Value, source reflect.Value, at uintptr, memo *map[reflect.Value]uintptr) uintptr {
	if v.Kind() != reflect.Array {
		return v.Pointer()
	}
	if v.CanAddr() {
		return v.UnsafeAddr()
	}
	if source.Kind() == reflect.Array {
		return at
	}
	var path []reflect.Value
	var box reflect.Value
	for source.Kind() == reflect.Interface || source.Kind() == reflect.Ptr {
		if source.Kind() == reflect.Ptr && memo != nil {
			if address, ok := (*memo)[source]; ok {
				for _, pointer := range path {
					(*memo)[pointer] = address
				}
				return address
			}
			path = append(path, source)
		}
		if source.Kind() == reflect.Interface {
			box = source
		}
		source = source.Elem()
		if source.Kind() == reflect.Array {
			break
		}
	}
	var result uintptr
	if box.IsValid() && box.CanInterface() && v.Type().Size() > unsafe.Sizeof(uintptr(0)) {
		var boxed = box.Interface()
		result = uintptr((*[2]unsafe.Pointer)(unsafe.Pointer(&boxed))[1])
	}
	if memo != nil && len(path) > 0 {
		if *memo == nil {
			*memo = make(map[reflect.Value]uintptr)
		}
		for _, pointer := range path {
			(*memo)[pointer] = result
		}
	}
	return result
}

// firstPointer is the first non-nil pointer unwrap follows from v, or the
// zero Value when it reaches anything else first.
func firstPointer(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Interface && !v.IsNil() {
		v = v.Elem()
	}
	if v.Kind() == reflect.Ptr && !v.IsNil() {
		return v
	}
	return reflect.Value{}
}

// deepEqualsVisited compares lhs and rhs; lhsAt and rhsAt are where they
// live when they are array elements of a known address, else 0.
func deepEqualsVisited(lhs reflect.Value, rhs reflect.Value, lhsAt uintptr, rhsAt uintptr, c *comparison) bool {
	c.depth++
	c.steps++
	var result = deepEqualsAt(lhs, rhs, lhsAt, rhsAt, c)
	c.depth--
	return result
}

func deepEqualsAt(lhsSource reflect.Value, rhsSource reflect.Value, lhsAt uintptr, rhsAt uintptr, c *comparison) bool {
	var tracking = c.tracking()
	if tracking {
		// A pair of pointers compared again is a cycle through them (a
		// pointer to an interface holding a value that points back), so it
		// counts as equal, as in reflect.DeepEqual.
		if l, r := firstPointer(lhsSource), firstPointer(rhsSource); l.IsValid() && r.IsValid() &&
			c.seen(visit{l.Pointer(), r.Pointer(), 0, l.Type(), r.Type()}) {
			return true
		}
	}
	var lhs, rhs = numberValue(unwrapMemo(lhsSource, &c.resolved)), numberValue(unwrapMemo(rhsSource, &c.resolved))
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
		var l, r uintptr
		if tracking {
			l, r = address(lhs, lhsSource, lhsAt, &c.addresses), address(rhs, rhsSource, rhsAt, &c.addresses)
			if c.seen(visit{l, r, lhs.Len(), lhs.Type(), rhs.Type()}) {
				return true
			}
		}
		for i := 0; i < lhs.Len(); i++ {
			if !deepEqualsVisited(lhs.Index(i), rhs.Index(i), elementAt(lhs, l, i), elementAt(rhs, r, i), c) {
				return false
			}
		}
		return true
	case reflect.Map:
		if rhs.Kind() != reflect.Map || lhs.Len() != rhs.Len() {
			return false
		}
		if tracking && c.seen(visit{lhs.Pointer(), rhs.Pointer(), lhs.Len(), lhs.Type(), rhs.Type()}) {
			return true
		}
		iter := lhs.MapRange()
		for iter.Next() {
			key := iter.Key()
			if !key.Type().AssignableTo(rhs.Type().Key()) {
				return false
			}
			rv := rhs.MapIndex(key)
			if !rv.IsValid() || !deepEqualsVisited(iter.Value(), rv, 0, 0, c) {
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

// elementAt is where element i of the array v, which lives at at, lives;
// 0 when at is unknown or v is not an array (a slice's elements are
// addressable themselves).
func elementAt(v reflect.Value, at uintptr, i int) uintptr {
	if at == 0 || v.Kind() != reflect.Array {
		return 0
	}
	return at + uintptr(i)*v.Type().Elem().Size()
}
