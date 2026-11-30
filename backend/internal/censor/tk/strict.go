package tk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
)

// decodeStrict decodes a TK answer into out and refuses what does not match the type exactly:
// an unknown field, and a missing one. encoding/json alone accepts a missing field as its zero
// value, and the censor would then measure a search that returned "nothing" when the answer
// had a different shape. A field tagged omitempty may be missing; a pointer without it must be
// present, null or not.
//
// The types are the server's own (doclist, search) wherever they are exported, so a censor
// built from the same commit as the server agrees with it by construction, and one built from
// another commit stops at the first difference instead of guessing.
func decodeStrict(body []byte, out any) error {
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		return fmt.Errorf("not JSON: %w", err)
	}
	if err := requireFields(raw, reflect.TypeOf(out).Elem(), "$"); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("unexpected answer: %w", err)
	}
	return nil
}

var timeType = reflect.TypeFor[time.Time]()

// requireFields walks raw alongside t and reports the first field t requires that raw lacks.
func requireFields(raw any, t reflect.Type, path string) error {
	for t.Kind() == reflect.Pointer {
		if raw == nil {
			return nil
		}
		t = t.Elem()
	}
	if raw == nil || t == timeType {
		return nil
	}
	switch t.Kind() {
	case reflect.Struct:
		obj, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: want an object", path)
		}
		return requireStructFields(obj, t, path)
	case reflect.Slice, reflect.Array:
		list, ok := raw.([]any)
		if !ok {
			return fmt.Errorf("%s: want a list", path)
		}
		for i, item := range list {
			if err := requireFields(item, t.Elem(), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case reflect.Map:
		obj, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: want an object", path)
		}
		for k, v := range obj {
			if err := requireFields(v, t.Elem(), path+"."+k); err != nil {
				return err
			}
		}
	}
	return nil
}

func requireStructFields(obj map[string]any, t reflect.Type, path string) error {
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, opts, tagged := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" && !tagged {
			continue
		}
		// An embedded struct without a name of its own lends its fields to the outer object.
		if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
			if err := requireStructFields(obj, f.Type, path); err != nil {
				return err
			}
			continue
		}
		if name == "" {
			name = f.Name
		}
		value, present := obj[name]
		if !present {
			if strings.Contains(","+opts+",", ",omitempty,") || strings.Contains(","+opts+",", ",omitzero,") {
				continue
			}
			return fmt.Errorf("%s.%s: missing", path, name)
		}
		if err := requireFields(value, f.Type, path+"."+name); err != nil {
			return err
		}
	}
	return nil
}
