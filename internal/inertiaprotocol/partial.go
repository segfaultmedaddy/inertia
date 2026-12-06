package inertiaprotocol

import (
	"encoding"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	jsonv2 "github.com/go-json-experiment/json"

	"go.segfaultmedaddy.com/inertia/internal/inertiaprop"
)

type partialFilter struct {
	only   []string
	except []string
}

func pathMatches(path, parent string) bool {
	return path == parent || strings.HasPrefix(path, parent+".")
}

func (f partialFilter) includes(path string) bool {
	return !f.excludes(path) && (len(f.only) == 0 ||
		slices.ContainsFunc(f.only, func(key string) bool { return pathMatches(path, key) }))
}

func (f partialFilter) excludes(path string) bool {
	return slices.ContainsFunc(f.except, func(key string) bool { return pathMatches(path, key) })
}

func (f partialFilter) selects(path string) bool {
	return f.includes(path) || (!f.excludes(path) && hasDescendant(f.only, path))
}

// selectsChild checks relative paths without building a path for every child.
// The parent has already passed selects, so no exclusion contains it.
func (f partialFilter) selectsChild(prefix, key string, includesParent bool) bool {
	for _, except := range f.except {
		if relative, ok := strings.CutPrefix(except, prefix); ok && pathMatches(key, relative) {
			return false
		}
	}

	if includesParent {
		return true
	}

	for _, only := range f.only {
		if relative, ok := strings.CutPrefix(only, prefix); ok &&
			(pathMatches(key, relative) || pathMatches(relative, key)) {
			return true
		}
	}

	return false
}

func hasDescendant(keys []string, path string) bool {
	prefix := path + "."
	for _, key := range keys {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}

	return false
}

func (f partialFilter) value(prop inertiaprop.Prop, value any) any {
	if prop.BypassPartialFilters() {
		return value
	}

	if lazy, ok := prop.(interface{ IsLazy() bool }); ok && !lazy.IsLazy() {
		return f.filterValue(prop.Key(), value)
	}

	return value
}

func (f partialFilter) filterValue(path string, value any) any {
	if !hasDescendant(f.only, path) && !hasDescendant(f.except, path) {
		return value
	}

	switch value.(type) {
	case json.Marshaler, jsonv2.MarshalerTo, encoding.TextMarshaler:
		return value
	}

	data := reflect.ValueOf(value)

	switch {
	case data.Kind() == reflect.Map && data.Type().Key().Kind() == reflect.String && !data.IsNil():
		return f.filterMap(path, data)
	case data.Kind() == reflect.Array || data.Kind() == reflect.Slice:
		if data.Type().Elem().Kind() == reflect.Uint8 ||
			(data.Kind() == reflect.Slice && data.IsNil()) {
			return value
		}

		return f.filterArray(path, data)
	default:
		return value
	}
}

func (f partialFilter) filterMap(path string, data reflect.Value) any {
	includesParent := f.includes(path)
	result := make(map[string]any, f.childCapacity(data.Len(), includesParent))
	key := reflect.New(data.Type().Key()).Elem()
	prefix := path + "."

	for iter := data.MapRange(); iter.Next(); {
		key.SetIterKey(iter)

		name := key.String()
		if name == "" || f.selectsChild(prefix, name, includesParent) {
			child := inertiaprop.QualifyPath(path, name)
			result[name] = f.filterValue(child, iter.Value().Interface())
		}
	}

	return result
}

func (f partialFilter) filterArray(path string, data reflect.Value) any {
	includesParent := f.includes(path)
	capacity := f.childCapacity(data.Len(), includesParent)
	items := make([]any, 0, capacity)
	prefix := path + "."

	var (
		sparse    map[string]any
		indexText [20]byte
	)

	for i := range data.Len() {
		index := strconv.AppendInt(indexText[:0], int64(i), 10)
		if !f.selectsChild(prefix, string(index), includesParent) {
			continue
		}

		key := string(index)

		if sparse == nil && i != len(items) {
			sparse = make(map[string]any, capacity)
			for index, item := range items {
				sparse[strconv.Itoa(index)] = item
			}
		}

		child := inertiaprop.QualifyPath(path, key)

		value := f.filterValue(child, data.Index(i).Interface())
		if sparse == nil {
			items = append(items, value)
		} else {
			sparse[key] = value
		}
	}

	if sparse != nil {
		return sparse
	}

	return items
}

func (f partialFilter) childCapacity(size int, includesParent bool) int {
	if includesParent {
		return size
	}

	return min(size, len(f.only))
}

func uniqueProps(props []inertiaprop.Prop) []inertiaprop.Prop {
	indices := make(map[string]int, len(props))

	var result []inertiaprop.Prop

	for i, prop := range props {
		key := prop.Key()
		if index, ok := indices[key]; ok {
			if result == nil {
				result = append(make([]inertiaprop.Prop, 0, len(props)), props[:i]...)
			}

			result[index] = prop
		} else if result != nil {
			indices[key] = len(result)
			result = append(result, prop)
		} else {
			indices[key] = i
		}
	}

	if result == nil {
		return props
	}

	return result
}

func sharedPropKeys(props []inertiaprop.Prop) []string {
	seen := make(map[string]bool, len(props))

	var keys []string

	for _, prop := range props {
		key, _, _ := strings.Cut(prop.Key(), ".")
		if !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}

	return keys
}

func nestProps(props map[string]any) map[string]any {
	var dotted []string

	for key := range props {
		if strings.Contains(key, ".") {
			dotted = append(dotted, key)
		}
	}

	if len(dotted) == 0 {
		return props
	}

	slices.Sort(dotted)

	props = maps.Clone(props)

	for _, key := range dotted {
		value := props[key]
		delete(props, key)
		setNestedProp(props, key, value)
	}

	return props
}

func setNestedProp(props map[string]any, path string, value any) {
	key, rest, nested := strings.Cut(path, ".")
	if !nested {
		props[key] = value
		return
	}

	object, ok := props[key].(map[string]any)
	if !ok || object == nil {
		object = make(map[string]any)

		existing := reflect.ValueOf(props[key])
		if existing.Kind() == reflect.Map && existing.Type().Key().Kind() == reflect.String {
			for iter := existing.MapRange(); iter.Next(); {
				object[iter.Key().String()] = iter.Value().Interface()
			}
		}
	} else {
		object = maps.Clone(object)
	}

	props[key] = object
	setNestedProp(object, rest, value)
}
