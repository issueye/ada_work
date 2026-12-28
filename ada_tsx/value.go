package tsx

import (
	"fmt"
	"math"
	"reflect"
	"strconv"

	"github.com/MoeForge/moejs/engine"
)

// Type aliases exported for host functions needing zero-overhead access to
// moejs engine values. Compatible directly with moejs.NativeFunc / moejs.Value.
type (
	Value      = engine.Value
	Realm      = engine.Realm
	Object     = engine.Object
	NativeFunc = engine.NativeFunc
)

// jsString constructs a JS string Value from a Go string.
func jsString(s string) engine.Value {
	return engine.StringValue(engine.FromHostString(s))
}

const (
	attrW       uint8 = 1 << 0
	attrE       uint8 = 1 << 1
	attrC       uint8 = 1 << 2
	attrDefault uint8 = attrW | attrE | attrC
	attrHidden  uint8 = attrW | attrC
)

// Handle wraps an opaque Go pointer so it can be passed through JavaScript and
// back into Go functions with zero serialization or copying.
type Handle[T any] struct {
	Ptr *T
}

type handleBox struct {
	val any
}

// WrapHandle creates a JS object holding ptr as internal state.
func WrapHandle[T any](r *engine.Realm, ptr *T) engine.Value {
	if ptr == nil {
		return engine.Null()
	}
	o := r.NewObject()
	o.SetInternal(handleBox{val: ptr})
	return engine.ObjectValue(o)
}

// UnwrapHandle extracts the *T stored in a JS Handle object.
func UnwrapHandle[T any](v engine.Value) (*T, bool) {
	if !v.IsObject() {
		return nil, false
	}
	box, ok := v.AsObject().Internal().(handleBox)
	if !ok {
		return nil, false
	}
	ptr, ok := box.val.(*T)
	return ptr, ok
}

// jsValueEqual implements JS SameValue (Object.is) for reactive signals.
func jsValueEqual(a, b engine.Value) bool {
	return engine.SameValue(a, b)
}

// valueToString converts a JS Value to a Go string with zero-allocation fast
// paths for strings, integers, booleans and nullish values.
func valueToString(r *engine.Realm, v engine.Value) string {
	switch {
	case v.IsString():
		s := v.AsString()
		if ascii, ok := s.ASCII(); ok {
			return ascii
		}
		return s.GoString()
	case v.IsUndefined(), v.IsNull():
		return ""
	case v.IsBool():
		if v.AsBool() {
			return "true"
		}
		return "false"
	case v.IsNumber():
		if i, ok := v.IsInt32(); ok {
			return strconv.FormatInt(int64(i), 10)
		}
		f := v.AsNumber()
		if math.IsNaN(f) {
			return "NaN"
		}
		if math.IsInf(f, 1) {
			return "Infinity"
		}
		if math.IsInf(f, -1) {
			return "-Infinity"
		}
		return strconv.FormatFloat(f, 'f', -1, 64)
	default:
		if r != nil {
			if s, err := r.ToString(v); err == nil {
				return s.GoString()
			}
		}
		return v.String()
	}
}

// valueToBool implements JS ToBoolean without allocations.
func valueToBool(v engine.Value) bool {
	switch {
	case v.IsBool():
		return v.AsBool()
	case v.IsUndefined(), v.IsNull():
		return false
	case v.IsNumber():
		f := v.AsNumber()
		return f != 0 && !math.IsNaN(f)
	case v.IsString():
		return v.AsString().Len() > 0
	case v.IsObject():
		return true
	case v.IsBigInt():
		return v.String() != "0"
	default:
		return true
	}
}

// valueToFloat64 extracts a float64 from a JS Value (0 if not numeric).
func valueToFloat64(v engine.Value) (float64, bool) {
	if v.IsNumber() {
		return v.AsNumber(), true
	}
	if v.IsString() {
		f, err := strconv.ParseFloat(valueToString(nil, v), 64)
		if err == nil {
			return f, true
		}
	}
	return 0, false
}

// valueToFloat32 extracts a float32 from a JS Value.
func valueToFloat32(v engine.Value) (float32, bool) {
	f, ok := valueToFloat64(v)
	return float32(f), ok
}

// valueToInt extracts an int from a JS Value.
func valueToInt(v engine.Value) (int, bool) {
	if i, ok := v.IsInt32(); ok {
		return int(i), true
	}
	if v.IsNumber() {
		return int(v.AsNumber()), true
	}
	return 0, false
}

// goToJS converts any Go value to a moejs Value using zero-reflection fast
// paths for primitives, []byte (Uint8Array), engine.Value, and Handle,
// falling back to r.FromGo for structs, slices and maps.
func goToJS(r *engine.Realm, v any) (engine.Value, error) {
	if v == nil {
		return engine.Null(), nil
	}
	switch x := v.(type) {
	case engine.Value:
		return x, nil
	case bool:
		return engine.Bool(x), nil
	case int:
		return engine.Int64Value(int64(x)), nil
	case int8:
		return engine.Int64Value(int64(x)), nil
	case int16:
		return engine.Int64Value(int64(x)), nil
	case int32:
		return engine.Int64Value(int64(x)), nil
	case int64:
		return engine.Int64Value(x), nil
	case uint:
		return engine.NumberValue(float64(x)), nil
	case uint8:
		return engine.Int64Value(int64(x)), nil
	case uint16:
		return engine.Int64Value(int64(x)), nil
	case uint32:
		return engine.Int64Value(int64(x)), nil
	case uint64:
		return engine.NumberValue(float64(x)), nil
	case float32:
		return engine.NumberValue(float64(x)), nil
	case float64:
		return engine.NumberValue(x), nil
	case string:
		return jsString(x), nil
	case []byte:
		o, err := r.NewUint8Array(x, nil)
		if err != nil {
			return engine.Undefined(), err
		}
		return engine.ObjectValue(o), nil
	case []string:
		vals := make([]engine.Value, len(x))
		for i, s := range x {
			vals[i] = jsString(s)
		}
		return engine.ObjectValue(r.NewArrayFromSlice(vals)), nil
	case []int:
		vals := make([]engine.Value, len(x))
		for i, n := range x {
			vals[i] = engine.Int64Value(int64(n))
		}
		return engine.ObjectValue(r.NewArrayFromSlice(vals)), nil
	case []float64:
		vals := make([]engine.Value, len(x))
		for i, n := range x {
			vals[i] = engine.NumberValue(n)
		}
		return engine.ObjectValue(r.NewArrayFromSlice(vals)), nil
	case handleBox:
		o := r.NewObject()
		o.SetInternal(x)
		return engine.ObjectValue(o), nil
	}
	return r.FromGo(v)
}

// jsToGo converts a moejs Value into a Go reflect.Value of target type t,
// using fast direct paths for primitives, []byte, engine.Value, and structs.
func jsToGo(r *engine.Realm, v engine.Value, t reflect.Type) (reflect.Value, error) {
	if t == valueType {
		return reflect.ValueOf(v), nil
	}
	if t == anyType {
		out, err := r.ToGoStrict(v)
		if err != nil {
			return reflect.Value{}, err
		}
		if out == nil {
			return reflect.Zero(t), nil
		}
		return reflect.ValueOf(out), nil
	}
	// Handle[T] or opaque pointer stored via SetInternal
	if v.IsObject() {
		if box, ok := v.AsObject().Internal().(handleBox); ok {
			bv := reflect.ValueOf(box.val)
			if bv.Type().AssignableTo(t) {
				return bv, nil
			}
		}
	}

	switch t.Kind() {
	case reflect.Bool:
		return reflect.ValueOf(valueToBool(v)).Convert(t), nil
	case reflect.String:
		return reflect.ValueOf(valueToString(r, v)).Convert(t), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		var n int64
		if i, ok := v.IsInt32(); ok {
			n = int64(i)
		} else if v.IsNumber() {
			n = int64(v.AsNumber())
		} else if v.IsString() {
			parsed, err := strconv.ParseInt(valueToString(nil, v), 10, 64)
			if err != nil {
				return reflect.Value{}, fmt.Errorf("tsx: expected integer, got %q", valueToString(nil, v))
			}
			n = parsed
		} else if !v.IsNullish() {
			return reflect.Value{}, fmt.Errorf("tsx: expected number, got %v", v.Type())
		}
		rv := reflect.New(t).Elem()
		rv.SetInt(n)
		return rv, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		var n uint64
		if i, ok := v.IsInt32(); ok && i >= 0 {
			n = uint64(i)
		} else if v.IsNumber() {
			n = uint64(v.AsNumber())
		} else if !v.IsNullish() {
			return reflect.Value{}, fmt.Errorf("tsx: expected unsigned number, got %v", v.Type())
		}
		rv := reflect.New(t).Elem()
		rv.SetUint(n)
		return rv, nil
	case reflect.Float32, reflect.Float64:
		var f float64
		if v.IsNumber() {
			f = v.AsNumber()
		} else if v.IsString() {
			parsed, err := strconv.ParseFloat(valueToString(nil, v), 64)
			if err != nil {
				return reflect.Value{}, fmt.Errorf("tsx: expected float, got %q", valueToString(nil, v))
			}
			f = parsed
		} else if !v.IsNullish() {
			return reflect.Value{}, fmt.Errorf("tsx: expected number, got %v", v.Type())
		}
		rv := reflect.New(t).Elem()
		rv.SetFloat(f)
		return rv, nil
	case reflect.Slice:
		// Fast zero-copy-friendly path for []byte from Uint8Array
		if t.Elem().Kind() == reflect.Uint8 && v.IsObject() {
			if elems, ok := v.AsObject().TypedArrayElements(); ok {
				if bs, ok := elems.([]uint8); ok {
					cp := make([]byte, len(bs))
					copy(cp, bs)
					return reflect.ValueOf(cp).Convert(t), nil
				}
			}
		}
		// Fast path for []string
		if t == stringSliceType && engine.IsArray(v) {
			return reflect.ValueOf(jsArrayToStrings(r, v.AsObject())), nil
		}
	}

	if v.IsNullish() {
		return reflect.Zero(t), nil
	}
	dst := reflect.New(t)
	if ok, err := r.Unmarshal(v, dst.Interface()); err != nil {
		return reflect.Value{}, err
	} else if ok {
		return dst.Elem(), nil
	}
	if r.ToGoInto(v, dst.Interface()) {
		return dst.Elem(), nil
	}
	return reflect.Value{}, fmt.Errorf("tsx: cannot convert JS %v to Go %s", v.Type(), t)
}

// jsToGoTyped converts a moejs Value directly into Go type T with zero-alloc
// fast paths for primitive types.
func jsToGoTyped[T any](r *engine.Realm, v engine.Value) (T, error) {
	var zero T
	switch dst := any(&zero).(type) {
	case *int:
		if i, ok := v.IsInt32(); ok {
			*dst = int(i)
			return zero, nil
		}
		if v.IsNumber() {
			*dst = int(v.AsNumber())
			return zero, nil
		}
		if v.IsNullish() {
			return zero, nil
		}
	case *int64:
		if i, ok := v.IsInt32(); ok {
			*dst = int64(i)
			return zero, nil
		}
		if v.IsNumber() {
			*dst = int64(v.AsNumber())
			return zero, nil
		}
		if v.IsNullish() {
			return zero, nil
		}
	case *float64:
		if v.IsNumber() {
			*dst = v.AsNumber()
			return zero, nil
		}
		if v.IsNullish() {
			return zero, nil
		}
	case *float32:
		if v.IsNumber() {
			*dst = float32(v.AsNumber())
			return zero, nil
		}
		if v.IsNullish() {
			return zero, nil
		}
	case *bool:
		*dst = valueToBool(v)
		return zero, nil
	case *string:
		*dst = valueToString(r, v)
		return zero, nil
	case *engine.Value:
		*dst = v
		return zero, nil
	}
	rv, err := jsToGo(r, v, reflect.TypeFor[T]())
	if err != nil {
		return zero, err
	}
	if !rv.IsValid() {
		return zero, nil
	}
	out, _ := rv.Interface().(T) // a nil interface, as undefined to any, is the zero T
	return out, nil
}

// jsArrayValues returns a slice of elements from a JS array (zero allocation
// on dense arrays!).
func jsArrayValues(r *engine.Realm, o *engine.Object) []engine.Value {
	if o == nil {
		return nil
	}
	if o.IsDenseArray() {
		return o.Elements()
	}
	n := int(o.ArrayLength())
	out := make([]engine.Value, n)
	for i := range n {
		v, err := o.GetIndex(r, uint32(i))
		if err == nil {
			out[i] = v
		}
	}
	return out
}

func jsArrayToStrings(r *engine.Realm, o *engine.Object) []string {
	vals := jsArrayValues(r, o)
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = valueToString(r, v)
	}
	return out
}

var (
	valueType       = reflect.TypeFor[engine.Value]()
	anyType         = reflect.TypeFor[any]()
	stringSliceType = reflect.TypeFor[[]string]()
)
