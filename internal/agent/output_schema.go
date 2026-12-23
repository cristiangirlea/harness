package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	MaxOutputSchemaBytes = 16 << 10
	maxAnswerBytes       = 1 << 20
	maxJSONDepth         = 32
)

type outputShape struct {
	kind     string
	required []string
	props    map[string]*outputShape
	items    *outputShape
	enum     map[string]bool
}

// ValidateOutputSchema checks even the branches that no answer may exercise.
func ValidateOutputSchema(raw json.RawMessage) error {
	_, err := parseOutputSchema(raw)
	return err
}

func parseOutputSchema(raw json.RawMessage) (*outputShape, error) {
	if raw == nil {
		return nil, nil
	}
	if len(raw) > MaxOutputSchemaBytes {
		return nil, fmt.Errorf("output_schema exceeds %d bytes", MaxOutputSchemaBytes)
	}
	obj, err := outputJSON(raw)
	if err == nil {
		var shape *outputShape
		shape, err = compileShape(obj)
		if err == nil {
			return shape, nil
		}
	}
	return nil, fmt.Errorf("output_schema: %w", err)
}

func compileShape(value any) (*outputShape, error) {
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("expected a schema object")
	}
	s := new(outputShape)
	for name, v := range obj {
		switch name {
		case "type":
			switch v {
			case "object", "array", "string", "number", "integer", "boolean", "null":
				s.kind = v.(string)
			default:
				return nil, errors.New("type must name a supported JSON type")
			}
		case "required":
			list, ok := v.([]any)
			if !ok {
				return nil, errors.New("required must be an array")
			}
			seen := map[string]bool{}
			for _, el := range list {
				k, ok := el.(string)
				if !ok || seen[k] {
					return nil, errors.New("required needs unique property names")
				}
				seen[k] = true
				s.required = append(s.required, k)
			}
		case "properties":
			fields, ok := v.(map[string]any)
			if !ok {
				return nil, errors.New("properties must be an object")
			}
			s.props = make(map[string]*outputShape, len(fields))
			for k, sub := range fields {
				child, err := compileShape(sub)
				if err != nil {
					return nil, fmt.Errorf("property %q: %w", k, err)
				}
				s.props[k] = child
			}
		case "items":
			child, err := compileShape(v)
			if err != nil {
				return nil, fmt.Errorf("items: %w", err)
			}
			s.items = child
		case "enum":
			list, ok := v.([]any)
			if !ok || len(list) == 0 {
				return nil, errors.New("enum must be a nonempty array")
			}
			s.enum = make(map[string]bool, len(list))
			for _, el := range list {
				s.enum[enumKey(el)] = true
			}
		default:
			return nil, fmt.Errorf("unsupported keyword %q", name)
		}
	}
	return s, nil
}

// Normalized numbers and sorted object keys make equality independent of spelling.
func enumKey(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

func (s *outputShape) check(v any) error {
	if s == nil {
		return nil
	}
	if s.enum != nil && !s.enum[enumKey(v)] {
		return errors.New("value is outside enum")
	}
	kind := "null"
	switch x := v.(type) {
	case map[string]any:
		kind = "object"
		for _, key := range s.required {
			if _, ok := x[key]; !ok {
				return fmt.Errorf("missing required property %q", key)
			}
		}
		for key, field := range x {
			if err := s.props[key].check(field); err != nil {
				return fmt.Errorf("property %q: %w", key, err)
			}
		}
	case []any:
		kind = "array"
		for i, el := range x {
			if err := s.items.check(el); err != nil {
				return fmt.Errorf("item %d: %w", i, err)
			}
		}
	case string:
		kind = "string"
	case bool:
		kind = "boolean"
	case json.Number:
		kind = "number"
		if s.kind == "integer" && !strings.Contains(x.String(), "e-") {
			kind = "integer"
		}
	}
	if s.kind != "" && s.kind != kind {
		return fmt.Errorf("expected %s, got %s", s.kind, kind)
	}
	return nil
}

// encoding/json alone replaces lone surrogates and accepts repeated names.
var surrogateEscape = regexp.MustCompile(`\\\\|\\u[dD][89aAbB][0-9a-fA-F]{2}\\u[dD][c-fC-F][0-9a-fA-F]{2}|\\u[dD][89a-fA-F][0-9a-fA-F]{2}`)

// ValidateJSON rejects ambiguous input before decoding a closed set of fields.
func ValidateJSON(raw []byte) error {
	_, err := outputJSON(raw)
	return err
}

func outputJSON(raw []byte) (any, error) {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, errors.New("expected one complete JSON value")
	}
	for _, match := range surrogateEscape.FindAll(raw, -1) {
		if len(match) == 6 {
			return nil, errors.New("unpaired Unicode surrogate")
		}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return outputValue(dec, 0)
}

func outputValue(dec *json.Decoder, depth int) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if _, container := token.(json.Delim); container && depth >= maxJSONDepth {
		return nil, fmt.Errorf("JSON nesting exceeds %d levels", maxJSONDepth)
	}
	switch token {
	case json.Delim('{'):
		obj := map[string]any{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			name := key.(string)
			if _, found := obj[name]; found {
				return nil, errors.New("duplicate JSON property")
			}
			obj[name], err = outputValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
		}
		_, err = dec.Token()
		return obj, err
	case json.Delim('['):
		list := []any{}
		for dec.More() {
			el, err := outputValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, el)
		}
		_, err = dec.Token()
		return list, err
	}
	if n, ok := token.(json.Number); ok {
		return decimal(n.String())
	}
	return token, nil
}

// Keep exact decimal equality without expanding a potentially huge exponent.
func decimal(n string) (json.Number, error) {
	var exp int64
	if i := strings.IndexAny(n, "eE"); i >= 0 {
		e, err := strconv.ParseInt(n[i+1:], 10, 32)
		if err != nil {
			return "", errors.New("JSON number exponent exceeds 32 bits")
		}
		exp = e
		n = n[:i]
	}
	if i := strings.IndexByte(n, '.'); i >= 0 {
		exp -= int64(len(n) - i - 1)
		n = n[:i] + n[i+1:]
	}
	digits := strings.TrimLeft(strings.TrimPrefix(n, "-"), "0")
	if digits == "" {
		return "0", nil
	}
	mantissa := strings.TrimRight(digits, "0")
	exp += int64(len(digits) - len(mantissa))
	if n[0] == '-' {
		mantissa = "-" + mantissa
	}
	return json.Number(mantissa + "e" + strconv.FormatInt(exp, 10)), nil
}
