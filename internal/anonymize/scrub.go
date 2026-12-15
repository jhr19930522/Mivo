package anonymize

import (
	"encoding/json"
	"reflect"
	"time"
)

var (
	timeType       = reflect.TypeOf(time.Time{})
	rawMessageType = reflect.TypeOf(json.RawMessage{})
)

type visitKey struct {
	ptr uintptr
	typ reflect.Type
}

// ScrubValue recursively scrubs strings inside v using dl without mutating v.
// It handles strings, []string, []any, map[string]any, map[string]string,
// []map[string]any, json.RawMessage, and arbitrary typed slices, arrays, maps,
// pointers, and structs (preserving Go types and unexported fields, and safely
// guarding against nil values, cyclic references, channels, and funcs).
func ScrubValue(dl *Denylist, v any) any {
	if dl.IsEmpty() || v == nil {
		return v
	}

	// Fast paths for the most common tool Data shapes.
	switch val := v.(type) {
	case string:
		return dl.Filter(val)
	case []string:
		if val == nil {
			return val
		}
		out := make([]string, len(val))
		for i, s := range val {
			out[i] = dl.Filter(s)
		}
		return out
	case map[string]string:
		if val == nil {
			return val
		}
		out := make(map[string]string, len(val))
		for k, s := range val {
			out[dl.Filter(k)] = dl.Filter(s)
		}
		return out
	case map[string]any:
		return scrubMapWithVisited(dl, val, nil)
	case []any:
		return scrubSliceAnyWithVisited(dl, val, nil)
	case []map[string]any:
		if val == nil {
			return val
		}
		out := make([]map[string]any, len(val))
		for i, m := range val {
			out[i] = scrubMapWithVisited(dl, m, nil)
		}
		return out
	case json.RawMessage:
		return scrubRawMessage(dl, val)
	case time.Time, *time.Time,
		bool, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, uintptr,
		float32, float64:
		return v
	}

	rv := reflect.ValueOf(v)
	visited := make(map[visitKey]reflect.Value)
	return scrubReflect(dl, rv, visited).Interface()
}

// ScrubMap recursively scrubs all keys and values of m using dl without
// mutating m.
func ScrubMap(dl *Denylist, m map[string]any) map[string]any {
	if dl.IsEmpty() || m == nil {
		return m
	}
	return scrubMapWithVisited(dl, m, nil)
}

func scrubMapWithVisited(dl *Denylist, m map[string]any, visited map[visitKey]reflect.Value) map[string]any {
	if m == nil {
		return nil
	}
	rv := reflect.ValueOf(m)
	key := visitKey{ptr: rv.Pointer(), typ: rv.Type()}
	if visited == nil {
		visited = make(map[visitKey]reflect.Value)
	} else if existing, ok := visited[key]; ok {
		return existing.Interface().(map[string]any)
	}

	out := make(map[string]any, len(m))
	visited[key] = reflect.ValueOf(out)
	for k, v := range m {
		nk := dl.Filter(k)
		out[nk] = scrubAnyWithVisited(dl, v, visited)
	}
	return out
}

func scrubSliceAnyWithVisited(dl *Denylist, s []any, visited map[visitKey]reflect.Value) []any {
	if s == nil {
		return nil
	}
	rv := reflect.ValueOf(s)
	var key visitKey
	if len(s) > 0 {
		key = visitKey{ptr: rv.Pointer(), typ: rv.Type()}
		if visited == nil {
			visited = make(map[visitKey]reflect.Value)
		} else if existing, ok := visited[key]; ok {
			return existing.Interface().([]any)
		}
	}

	out := make([]any, len(s))
	if len(s) > 0 {
		visited[key] = reflect.ValueOf(out)
	}
	for i, elem := range s {
		out[i] = scrubAnyWithVisited(dl, elem, visited)
	}
	return out
}

func scrubAnyWithVisited(dl *Denylist, v any, visited map[visitKey]reflect.Value) any {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case string:
		return dl.Filter(val)
	case []string:
		if val == nil {
			return val
		}
		out := make([]string, len(val))
		for i, s := range val {
			out[i] = dl.Filter(s)
		}
		return out
	case map[string]string:
		if val == nil {
			return val
		}
		out := make(map[string]string, len(val))
		for k, s := range val {
			out[dl.Filter(k)] = dl.Filter(s)
		}
		return out
	case map[string]any:
		return scrubMapWithVisited(dl, val, visited)
	case []any:
		return scrubSliceAnyWithVisited(dl, val, visited)
	case []map[string]any:
		if val == nil {
			return val
		}
		out := make([]map[string]any, len(val))
		for i, m := range val {
			out[i] = scrubMapWithVisited(dl, m, visited)
		}
		return out
	case json.RawMessage:
		return scrubRawMessage(dl, val)
	case time.Time, *time.Time,
		bool, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, uintptr,
		float32, float64:
		return v
	}

	if visited == nil {
		visited = make(map[visitKey]reflect.Value)
	}
	return scrubReflect(dl, reflect.ValueOf(v), visited).Interface()
}

func scrubRawMessage(dl *Denylist, raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return json.RawMessage(dl.Filter(string(raw)))
	}
	scrubbed := ScrubValue(dl, decoded)
	encoded, err := json.Marshal(scrubbed)
	if err != nil {
		return json.RawMessage(dl.Filter(string(raw)))
	}
	return json.RawMessage(encoded)
}

func scrubReflect(dl *Denylist, rv reflect.Value, visited map[visitKey]reflect.Value) reflect.Value {
	if !rv.IsValid() {
		return rv
	}

	rt := rv.Type()
	if rt == timeType {
		return rv
	}
	if rt == rawMessageType {
		return reflect.ValueOf(scrubRawMessage(dl, rv.Interface().(json.RawMessage)))
	}

	switch rv.Kind() {
	case reflect.String:
		filtered := dl.Filter(rv.String())
		dst := reflect.New(rt).Elem()
		dst.SetString(filtered)
		return dst

	case reflect.Interface:
		if rv.IsNil() {
			return rv
		}
		inner := scrubReflect(dl, rv.Elem(), visited)
		dst := reflect.New(rt).Elem()
		if inner.IsValid() && inner.Type().AssignableTo(rt) {
			dst.Set(inner)
			return dst
		}
		return rv

	case reflect.Pointer:
		if rv.IsNil() {
			return rv
		}
		key := visitKey{ptr: rv.Pointer(), typ: rt}
		if existing, ok := visited[key]; ok {
			return existing
		}
		dst := reflect.New(rt.Elem())
		visited[key] = dst
		elem := scrubReflect(dl, rv.Elem(), visited)
		if elem.IsValid() && elem.Type().AssignableTo(rt.Elem()) {
			dst.Elem().Set(elem)
		}
		return dst

	case reflect.Slice:
		if rv.IsNil() {
			return rv
		}
		// Leave arbitrary []byte binary payloads intact (json.RawMessage is handled above).
		if rt.Elem().Kind() == reflect.Uint8 && rt.Elem().PkgPath() == "" {
			return rv
		}
		n := rv.Len()
		var key visitKey
		if n > 0 {
			key = visitKey{ptr: rv.Pointer(), typ: rt}
			if existing, ok := visited[key]; ok {
				return existing
			}
		}
		dst := reflect.MakeSlice(rt, n, n)
		if n > 0 {
			visited[key] = dst
		}
		for i := 0; i < n; i++ {
			elem := scrubReflect(dl, rv.Index(i), visited)
			if elem.IsValid() && elem.Type().AssignableTo(rt.Elem()) {
				dst.Index(i).Set(elem)
			}
		}
		return dst

	case reflect.Array:
		n := rv.Len()
		dst := reflect.New(rt).Elem()
		for i := 0; i < n; i++ {
			elem := scrubReflect(dl, rv.Index(i), visited)
			if elem.IsValid() && elem.Type().AssignableTo(rt.Elem()) {
				dst.Index(i).Set(elem)
			}
		}
		return dst

	case reflect.Map:
		if rv.IsNil() {
			return rv
		}
		key := visitKey{ptr: rv.Pointer(), typ: rt}
		if existing, ok := visited[key]; ok {
			return existing
		}
		dst := reflect.MakeMapWithSize(rt, rv.Len())
		visited[key] = dst
		iter := rv.MapRange()
		for iter.Next() {
			mk := scrubReflect(dl, iter.Key(), visited)
			mv := scrubReflect(dl, iter.Value(), visited)
			if !mk.IsValid() || !mk.Type().AssignableTo(rt.Key()) {
				mk = iter.Key()
			}
			if !mv.IsValid() || !mv.Type().AssignableTo(rt.Elem()) {
				mv = iter.Value()
			}
			dst.SetMapIndex(mk, mv)
		}
		return dst

	case reflect.Struct:
		dst := reflect.New(rt).Elem()
		// Copy first so unexported fields remain intact without panicking.
		dst.Set(rv)
		numFields := rt.NumField()
		for i := 0; i < numFields; i++ {
			sf := rt.Field(i)
			if !sf.IsExported() {
				continue
			}
			fieldDst := dst.Field(i)
			if !fieldDst.CanSet() {
				continue
			}
			scrubbed := scrubReflect(dl, rv.Field(i), visited)
			if scrubbed.IsValid() && scrubbed.Type().AssignableTo(fieldDst.Type()) {
				fieldDst.Set(scrubbed)
			}
		}
		return dst

	default:
		// Numbers, bools, channels, funcs, unsafe.Pointer: return untouched.
		return rv
	}
}
