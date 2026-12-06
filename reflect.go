package furlong

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"time"
)

var (
	timeType     = reflect.TypeOf(time.Time{})
	datetimeType = reflect.TypeOf(Datetime{})
	valueType    = reflect.TypeOf(Value{})
)

func sortedKeys(v *Value) []string {
	keys := v.Keys()
	sort.Strings(keys)
	return keys
}

// Unmarshal decodes a TOML document into the Go value dst points to.
// Structs match keys by `toml:"name"` tag, then by exact field name, then
// case-insensitively; `toml:"-"` skips a field (`toml:"-,"` names the
// key "-") and unknown keys are ignored. Embedded structs without a tag are flattened, as encoding/json
// does. Offset datetimes go into time.Time; any datetime kind goes into
// Datetime; a field of type Value or *Value receives a copy of the
// subtree. Targets of type any receive the values of Value.Interface.
//
// Nothing is converted with loss: an integer that does not fit the Go
// integer type, a negative integer for an unsigned type, an integer that
// a float type cannot represent exactly, a float for an integer type, a
// float beyond float32 range and a local datetime for time.Time are all
// errors.
func Unmarshal(data []byte, dst any) error {
	root, err := Decode(data)
	if err != nil {
		return err
	}
	return root.Decode(dst)
}

// Decode stores the tree into the Go value dst points to; see Unmarshal.
func (v *Value) Decode(dst any) error {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fmt.Errorf("toml: Decode needs a non-nil pointer, got %T", dst)
	}
	return store(v, rv.Elem(), "")
}

func at(v *Value) string {
	if v.Line > 0 {
		return fmt.Sprintf("toml: line %d, column %d: ", v.Line, v.Col)
	}
	return "toml: "
}

func mismatch(v *Value, rv reflect.Value, path string) error {
	if path == "" {
		path = "the document root"
	}
	return fmt.Errorf("%scannot store %s %s into Go type %s", at(v), v.Kind, path, rv.Type())
}

func rangeErr(v *Value, rv reflect.Value, path, why string) error {
	return fmt.Errorf("%s%s %s Go type %s (%s)", at(v), v.text(), why, rv.Type(), path)
}

// text is the source spelling of a number, or its canonical form.
func (v *Value) text() string {
	if v.Raw != "" {
		return v.Raw
	}
	if v.Kind == Float {
		return encodeFloat(v)
	}
	return fmt.Sprint(v.Int)
}

func fieldName(f reflect.StructField) (name string, omitEmpty, skip bool) {
	tag := f.Tag.Get("toml")
	name, opts, _ := strings.Cut(tag, ",")
	if tag == "-" || !f.IsExported() && !f.Anonymous {
		return "", false, true
	}
	return name, opts == "omitempty", false
}

// embedded reports whether an untagged anonymous field is a struct (or a
// pointer to one) whose fields are promoted into the enclosing table.
func embedded(f reflect.StructField, name string) (ok, ptr bool) {
	if !f.Anonymous || name != "" {
		return false, false
	}
	t := f.Type
	if ptr = t.Kind() == reflect.Pointer; ptr {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct && t != timeType && t != datetimeType && t != valueType, ptr
}

// maxEmbed stops a type that embeds a pointer to itself.
const maxEmbed = 16

func store(v *Value, rv reflect.Value, path string) error {
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			rv.Set(reflect.New(rv.Type().Elem()))
		}
		return store(v, rv.Elem(), path)
	case reflect.Interface:
		if rv.NumMethod() != 0 {
			return mismatch(v, rv, path)
		}
		rv.Set(reflect.ValueOf(v.Interface()))
		return nil
	}
	switch rv.Type() {
	case valueType:
		rv.Set(reflect.ValueOf(*v.Clone()))
		return nil
	case timeType:
		if v.Kind != OffsetDateTime {
			return mismatch(v, rv, path)
		}
		rv.Set(reflect.ValueOf(v.Time.Time()))
		return nil
	case datetimeType:
		if v.Kind < OffsetDateTime || v.Kind > LocalTime {
			return mismatch(v, rv, path)
		}
		rv.Set(reflect.ValueOf(v.Time))
		return nil
	}
	k := rv.Kind()
	switch {
	case v.Kind == String && k == reflect.String:
		rv.SetString(v.Str)
	case v.Kind == Bool && k == reflect.Bool:
		rv.SetBool(v.Bool)
	case v.Kind == Integer && k >= reflect.Int && k <= reflect.Int64:
		if rv.OverflowInt(v.Int) {
			return rangeErr(v, rv, path, "overflows")
		}
		rv.SetInt(v.Int)
	case v.Kind == Integer && k >= reflect.Uint && k <= reflect.Uintptr:
		if v.Int < 0 || rv.OverflowUint(uint64(v.Int)) {
			return rangeErr(v, rv, path, "overflows")
		}
		rv.SetUint(uint64(v.Int))
	case v.Kind == Integer && (k == reflect.Float32 || k == reflect.Float64):
		// Exact only: every integer up to 2^24 (float32) or 2^53 (float64).
		limit := int64(1) << 53
		if k == reflect.Float32 {
			limit = 1 << 24
		}
		if v.Int > limit || v.Int < -limit {
			return rangeErr(v, rv, path, "is not exactly representable in")
		}
		rv.SetFloat(float64(v.Int))
	case v.Kind == Float && (k == reflect.Float32 || k == reflect.Float64):
		if rv.OverflowFloat(v.Float) {
			return rangeErr(v, rv, path, "overflows")
		}
		rv.SetFloat(v.Float)
	case v.Kind == Array && k == reflect.Slice:
		s := reflect.MakeSlice(rv.Type(), len(v.Elems), len(v.Elems))
		for i, el := range v.Elems {
			if err := store(el, s.Index(i), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		rv.Set(s)
	case v.Kind == Array && k == reflect.Array:
		if rv.Len() != len(v.Elems) {
			return fmt.Errorf("%sarray %s has %d elements, Go type %s needs %d", at(v), path, len(v.Elems), rv.Type(), rv.Len())
		}
		for i, el := range v.Elems {
			if err := store(el, rv.Index(i), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case v.Kind == Table && k == reflect.Map && rv.Type().Key().Kind() == reflect.String:
		if rv.IsNil() {
			rv.Set(reflect.MakeMap(rv.Type()))
		}
		for _, e := range v.entries() {
			el := reflect.New(rv.Type().Elem()).Elem()
			if err := store(e.val, el, path+"."+e.key); err != nil {
				return err
			}
			rv.SetMapIndex(reflect.ValueOf(e.key).Convert(rv.Type().Key()), el)
		}
	case v.Kind == Table && k == reflect.Struct:
		_, err := storeStruct(v, rv, path, 0)
		return err
	default:
		return mismatch(v, rv, path)
	}
	return nil
}

// storeStruct fills the fields of a struct from a table and returns how
// many fields it stored.
func storeStruct(v *Value, rv reflect.Value, path string, depth int) (n int, err error) {
	t := rv.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, _, skip := fieldName(f)
		if skip {
			continue
		}
		if emb, ptr := embedded(f, name); emb {
			var m int
			switch {
			case depth >= maxEmbed:
			case !ptr:
				m, err = storeStruct(v, rv.Field(i), path, depth+1)
			case f.IsExported() && !rv.Field(i).IsNil():
				m, err = storeStruct(v, rv.Field(i).Elem(), path, depth+1)
			case f.IsExported():
				// Allocate the embedded pointer only if a key lands in it.
				fresh := reflect.New(f.Type.Elem())
				if m, err = storeStruct(v, fresh.Elem(), path, depth+1); m > 0 && err == nil {
					rv.Field(i).Set(fresh)
				}
			}
			if n += m; err != nil {
				return n, err
			}
			continue
		}
		if !f.IsExported() {
			continue
		}
		var c *Value
		if name != "" {
			c = v.Get(name)
		} else if c = v.Get(f.Name); c == nil {
			for _, e := range v.entries() {
				if strings.EqualFold(e.key, f.Name) {
					name, c = e.key, e.val
					break
				}
			}
		}
		if c == nil {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if err := store(c, rv.Field(i), strings.TrimPrefix(path+"."+name, ".")); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Marshal encodes a Go struct or map as a TOML document. Map keys are
// sorted; struct fields keep their order and honour `toml:"name"`,
// `toml:"name,omitempty"` and `toml:"-"`. omitempty leaves out false, 0,
// nil pointers and interfaces, zero structs, and empty strings, slices,
// arrays and maps. Nil pointers, nil interfaces and nil maps are always
// left out. Embedded structs without a tag are flattened; on a name clash
// the outer field wins. A time.Time must have a year from 0 to 9999 and a
// UTC offset of whole minutes.
func Marshal(src any) ([]byte, error) {
	v, err := ToValue(src)
	if err != nil {
		return nil, err
	}
	return Encode(v)
}

// ToValue converts a Go value to a tree; see Marshal for the rules.
func ToValue(src any) (*Value, error) {
	v, err := toValue(reflect.ValueOf(src), 0)
	if err == nil && v == nil {
		err = fmt.Errorf("toml: cannot encode a nil value")
	}
	return v, err
}

func toValue(rv reflect.Value, depth int) (*Value, error) {
	if !rv.IsValid() {
		return nil, nil
	}
	if depth > 2*MaxDepth {
		return nil, fmt.Errorf("toml: value is nested too deeply to encode")
	}
	switch x := rv.Interface().(type) {
	case *Value:
		return x, nil
	case Value:
		return &x, nil
	case time.Time:
		_, off := x.Zone()
		if x.Year() < 0 || x.Year() > 9999 || off%60 != 0 {
			return nil, fmt.Errorf("toml: time %s cannot be written as a TOML datetime (year 0 to 9999, offset in whole minutes)", x.Format(time.RFC3339Nano))
		}
		return NewDatetime(Datetime{Kind: OffsetDateTime, Year: int16(x.Year()), Month: int8(x.Month()), Day: int8(x.Day()),
			Hour: int8(x.Hour()), Minute: int8(x.Minute()), Second: int8(x.Second()), Nanosecond: int32(x.Nanosecond()), Offset: int16(off / 60)}), nil
	case Datetime:
		if x.Kind < OffsetDateTime || x.Kind > LocalTime {
			return nil, fmt.Errorf("toml: Datetime has no datetime Kind")
		}
		return NewDatetime(x), nil
	}
	switch k := rv.Kind(); {
	case k == reflect.Pointer || k == reflect.Interface:
		if rv.IsNil() {
			return nil, nil
		}
		return toValue(rv.Elem(), depth+1)
	case k == reflect.String:
		return NewString(rv.String()), nil
	case k == reflect.Bool:
		return NewBool(rv.Bool()), nil
	case k >= reflect.Int && k <= reflect.Int64:
		return NewInt(rv.Int()), nil
	case k >= reflect.Uint && k <= reflect.Uintptr:
		if rv.Uint() > math.MaxInt64 {
			return nil, fmt.Errorf("toml: %d does not fit in a TOML integer", rv.Uint())
		}
		return NewInt(int64(rv.Uint())), nil
	case k == reflect.Float32 || k == reflect.Float64:
		return NewFloat(rv.Float()), nil
	case k == reflect.Slice || k == reflect.Array:
		a := NewArray()
		a.Elems = []*Value{}
		for i := 0; i < rv.Len(); i++ {
			el, err := toValue(rv.Index(i), depth+1)
			if err != nil {
				return nil, err
			}
			if el == nil {
				return nil, fmt.Errorf("toml: arrays cannot hold nil")
			}
			a.Elems = append(a.Elems, el)
		}
		return a, nil
	case k == reflect.Map && rv.Type().Key().Kind() == reflect.String:
		if rv.IsNil() {
			return nil, nil
		}
		t := NewTable()
		keys := rv.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		for _, key := range keys {
			el, err := toValue(rv.MapIndex(key), depth+1)
			if err != nil {
				return nil, err
			}
			if el != nil {
				t.Set(key.String(), el)
			}
		}
		return t, nil
	case k == reflect.Struct:
		t := NewTable()
		return t, structFields(t, rv, depth)
	}
	return nil, fmt.Errorf("toml: cannot encode Go type %s", rv.Type())
}

func isEmpty(rv reflect.Value) bool {
	switch rv.Kind() {
	case reflect.String, reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() == 0
	}
	return rv.IsZero()
}

// structFields adds the fields of a struct to t. Fields promoted from an
// embedded struct never replace a field of the struct itself, wherever
// the two are declared; of two embedded structs the first one wins.
func structFields(t *Value, rv reflect.Value, depth int) error {
	if depth > 2*MaxDepth {
		return fmt.Errorf("toml: value is nested too deeply to encode")
	}
	own := map[string]bool{}
	for i := 0; i < rv.NumField(); i++ {
		f := rv.Type().Field(i)
		name, omitEmpty, skip := fieldName(f)
		if skip {
			continue
		}
		fv := rv.Field(i)
		if emb, ptr := embedded(f, name); emb {
			if ptr && fv.IsNil() {
				continue
			}
			if ptr {
				fv = fv.Elem()
			}
			sub := NewTable()
			if err := structFields(sub, fv, depth+1); err != nil {
				return err
			}
			for _, e := range sub.entries() {
				if !own[e.key] && t.Get(e.key) == nil {
					t.add(e.key, e.val)
				}
			}
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		own[name] = true
		t.Delete(name) // a promoted field of the same name is shadowed
		if omitEmpty && isEmpty(fv) {
			continue
		}
		el, err := toValue(fv, depth+1)
		if err != nil {
			return err
		}
		if el != nil {
			t.Set(name, el)
		}
	}
	return nil
}
