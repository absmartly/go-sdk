// Package membership lets the in operator compare its needle with every
// element of a list in one comparison session, so the work the evaluator
// shares between comparisons (resolved pointer chains, the step budget of
// its direct path) is shared across the list too.
package membership

import "reflect"

// Contains reports whether needle compares equal, by Evaluator.Compare, to
// any element of list, a slice or array. Package eval sets it.
var Contains func(list reflect.Value, needle reflect.Value) bool
