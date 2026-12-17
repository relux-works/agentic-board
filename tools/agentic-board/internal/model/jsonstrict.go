package model

import (
	"bytes"
	"encoding/json"
	"io"
)

// DecodeStrictJSONObject validates that data encodes exactly one JSON object
// with zero trailing tokens, no unknown struct fields, exact canonical
// lowercase keys on struct objects (preventing Go's case-insensitive struct
// field aliasing such as "elements" + "Elements"), and no duplicate keys at
// any nesting depth. Keys inside top-level map fields listed in
// caseSensitiveMaps (such as "blobs") allow mixed case while still rejecting
// exact duplicates.
func DecodeStrictJSONObject(data []byte, dst any, caseSensitiveMaps map[string]bool) error {
	if err := validateJSONObjectKeys(data, caseSensitiveMaps); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return NewError(CodeInvalidRequest, "invalid JSON object: "+err.Error())
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return NewError(CodeInvalidRequest, "expected a single JSON object")
	}
	return nil
}

const maxJSONDepth = 64

func validateJSONObjectKeys(data []byte, caseSensitiveMaps map[string]bool) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return NewError(CodeInvalidRequest, "expected a JSON object")
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return NewError(CodeInvalidRequest, "expected a JSON object")
	}
	if err := walkObject(dec, true, false, 1, caseSensitiveMaps); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return NewError(CodeInvalidRequest, "expected a single JSON object")
	}
	return nil
}

func isCanonicalStructKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func walkObject(dec *json.Decoder, isRoot, caseSensitive bool, depth int, caseSensitiveMaps map[string]bool) error {
	if depth > maxJSONDepth {
		return NewError(CodeInvalidRequest, "JSON nesting exceeds maximum depth")
	}
	seen := make(map[string]bool)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return NewError(CodeInvalidRequest, "invalid JSON object key")
		}
		key, ok := tok.(string)
		if !ok {
			return NewError(CodeInvalidRequest, "expected string object key")
		}
		if caseSensitive {
			if seen[key] {
				return NewError(CodeInvalidRequest, "duplicate JSON key: "+key)
			}
			seen[key] = true
		} else {
			if !isCanonicalStructKey(key) {
				return NewError(CodeInvalidRequest, "non-canonical JSON field name: "+key)
			}
			if seen[key] {
				return NewError(CodeInvalidRequest, "duplicate JSON field: "+key)
			}
			seen[key] = true
		}
		childCaseSensitive := isRoot && caseSensitiveMaps[key]
		if err := walkValue(dec, childCaseSensitive, depth+1, caseSensitiveMaps); err != nil {
			return err
		}
	}
	// Consume closing '}'
	tok, err := dec.Token()
	if err != nil {
		return NewError(CodeInvalidRequest, "unterminated JSON object")
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '}' {
		return NewError(CodeInvalidRequest, "expected end of JSON object")
	}
	return nil
}

func walkValue(dec *json.Decoder, caseSensitive bool, depth int, caseSensitiveMaps map[string]bool) error {
	if depth > maxJSONDepth {
		return NewError(CodeInvalidRequest, "JSON nesting exceeds maximum depth")
	}
	tok, err := dec.Token()
	if err != nil {
		return NewError(CodeInvalidRequest, "unexpected end of JSON value")
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		return walkObject(dec, false, caseSensitive, depth, caseSensitiveMaps)
	case '[':
		for dec.More() {
			if err := walkValue(dec, false, depth+1, caseSensitiveMaps); err != nil {
				return err
			}
		}
		end, err := dec.Token()
		if err != nil {
			return NewError(CodeInvalidRequest, "unterminated JSON array")
		}
		if d, ok := end.(json.Delim); !ok || d != ']' {
			return NewError(CodeInvalidRequest, "expected end of JSON array")
		}
		return nil
	default:
		return NewError(CodeInvalidRequest, "unexpected JSON delimiter")
	}
}
