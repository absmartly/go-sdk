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

// maxDepth bounds how many pointers or interfaces unwrap follows, so a
// pointer to itself ends instead of looping forever.
const maxDepth = 64

func unwrap(v reflect.Value) reflect.Value {
	for depth := 0; v.IsValid() && (v.Kind() == reflect.Interface || v.Kind() == reflect.Ptr); depth++ {
		if v.IsNil() || depth == maxDepth {
			return reflect.Value{}
		}
		v = v.Elem()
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

// visit is a pair of slices, maps or arrays being compared, as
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
	depth   int
	steps   int
	visited map[visit]bool
}

func deepEquals(lhs reflect.Value, rhs reflect.Value) bool {
	return deepEqualsVisited(lhs, rhs, &comparison{})
}

// seen reports whether lhs and rhs were already compared, recording them if
// not. A pair compared again is either a cycle, or shared data whose first
// comparison decides the result, so it counts as equal: this ends cyclic
// values and keeps shared ones linear.
func seen(lhs, lhsBox, rhs, rhsBox reflect.Value, c *comparison) bool {
	if c.depth < trackDepth && c.steps < trackSteps {
		return false
	}
	var l, r = address(lhs, lhsBox), address(rhs, rhsBox)
	if l == 0 || r == 0 {
		return false
	}
	var length int
	if lhs.Kind() != reflect.Ptr {
		length = lhs.Len()
	}
	var v = visit{l, r, length, lhs.Type(), rhs.Type()}
	if c.visited == nil {
		c.visited = map[visit]bool{}
	} else if c.visited[v] {
		return true
	}
	c.visited[v] = true
	return false
}

// address is where a slice's or map's data, or an array, lives; 0 for a nil
// slice or map, or an array with no address of its own.
//
// An array held by value in an interface, box, is identified by the
// interface's data word, which every copy of that interface value shares.
// The word points to the array when the array is larger than a pointer; a
// smaller one may be stored in the word itself, so it gets no address. Such
// an array can only nest through a pointer or a map, which have addresses of
// their own.
func address(v reflect.Value, box reflect.Value) uintptr {
	if v.Kind() != reflect.Array {
		return v.Pointer()
	}
	if v.CanAddr() {
		return v.UnsafeAddr()
	}
	if box.IsValid() && box.Kind() == reflect.Interface && box.CanInterface() && v.Type().Size() > unsafe.Sizeof(uintptr(0)) {
		var boxed = box.Interface()
		return uintptr((*[2]unsafe.Pointer)(unsafe.Pointer(&boxed))[1])
	}
	return 0
}

// unwrapBoxed is unwrap, also returning the last interface it went through,
// which holds the result when the result is not addressable.
// firstPointer is the first non-nil pointer unwrap would follow from v, or
// the zero Value when it reaches anything else first.
func firstPointer(v reflect.Value) reflect.Value {
	for depth := 0; v.IsValid() && v.Kind() == reflect.Interface && !v.IsNil() && depth < maxDepth; depth++ {
		v = v.Elem()
	}
	if v.IsValid() && v.Kind() == reflect.Ptr && !v.IsNil() {
		return v
	}
	return reflect.Value{}
}

func unwrapBoxed(v reflect.Value) (reflect.Value, reflect.Value) {
	var box reflect.Value
	for depth := 0; v.IsValid() && (v.Kind() == reflect.Interface || v.Kind() == reflect.Ptr); depth++ {
		if v.IsNil() || depth == maxDepth {
			return reflect.Value{}, box
		}
		if v.Kind() == reflect.Interface {
			box = v
		}
		v = v.Elem()
	}
	return v, box
}

func deepEqualsVisited(lhs reflect.Value, rhs reflect.Value, c *comparison) bool {
	c.depth++
	c.steps++
	var result = deepEqualsAt(lhs, rhs, c)
	c.depth--
	return result
}

func deepEqualsAt(lhs reflect.Value, rhs reflect.Value, c *comparison) bool {
	var lhsBox, rhsBox reflect.Value
	if c.depth < trackDepth && c.steps < trackSteps {
		// Nothing is recorded yet, so the boxes are not needed.
		lhs, rhs = unwrap(lhs), unwrap(rhs)
	} else {
		// A pair of pointers compared again is a cycle through them (a
		// pointer to an interface holding a value that points back), so it
		// counts as equal, as in reflect.DeepEqual.
		if l, r := firstPointer(lhs), firstPointer(rhs); l.IsValid() && r.IsValid() && seen(l, reflect.Value{}, r, reflect.Value{}, c) {
			return true
		}
		lhs, lhsBox = unwrapBoxed(lhs)
		rhs, rhsBox = unwrapBoxed(rhs)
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
		if seen(lhs, lhsBox, rhs, rhsBox, c) {
			return true
		}
		for i := 0; i < lhs.Len(); i++ {
			if !deepEqualsVisited(lhs.Index(i), rhs.Index(i), c) {
				return false
			}
		}
		return true
	case reflect.Map:
		if rhs.Kind() != reflect.Map || lhs.Len() != rhs.Len() {
			return false
		}
		if seen(lhs, lhsBox, rhs, rhsBox, c) {
			return true
		}
		iter := lhs.MapRange()
		for iter.Next() {
			key := iter.Key()
			if !key.Type().AssignableTo(rhs.Type().Key()) {
				return false
			}
			rv := rhs.MapIndex(key)
			if !rv.IsValid() || !deepEqualsVisited(iter.Value(), rv, c) {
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
