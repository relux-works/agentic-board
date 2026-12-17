package model

import (
	"bytes"
	"encoding/json"
	"io"
	"unicode/utf8"
)

// DecodeStrictJSONObject validates that data encodes exactly one JSON object
// with zero trailing tokens, no unknown struct fields, exact canonical
// lowercase keys on struct objects (preventing Go's case-insensitive struct
// field aliasing such as "elements" + "Elements"), and no duplicate keys at
// any nesting depth. Keys inside top-level map fields listed in
// caseSensitiveMaps (such as "blobs") allow mixed case while still rejecting
// exact duplicates.
func DecodeStrictJSONObject(data []byte, dst any, caseSensitiveMaps map[string]bool) error {
	if !utf8.Valid(data) {
		return NewError(CodeInvalidRequest, "JSON input must be valid UTF-8")
	}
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

type jsonKeyScanner struct {
	data []byte
	pos  int
}

func (s *jsonKeyScanner) skipWS() {
	for s.pos < len(s.data) {
		switch s.data[s.pos] {
		case ' ', '\t', '\r', '\n':
			s.pos++
		default:
			return
		}
	}
}

func (s *jsonKeyScanner) scanStringSpan() (int, int, error) {
	if s.pos >= len(s.data) || s.data[s.pos] != '"' {
		return 0, 0, NewError(CodeInvalidRequest, "expected JSON string")
	}
	start := s.pos
	i := start + 1
	for {
		idx := bytes.IndexByte(s.data[i:], '"')
		if idx < 0 {
			return 0, 0, NewError(CodeInvalidRequest, "unterminated JSON string")
		}
		q := i + idx
		bs := 0
		for j := q - 1; j > start && s.data[j] == '\\'; j-- {
			bs++
		}
		if bs%2 == 0 {
			s.pos = q + 1
			return start, s.pos, nil
		}
		i = q + 1
	}
}

func validateJSONObjectKeys(data []byte, caseSensitiveMaps map[string]bool) error {
	s := jsonKeyScanner{data: data}
	s.skipWS()
	if s.pos >= len(s.data) || s.data[s.pos] != '{' {
		return NewError(CodeInvalidRequest, "expected a JSON object")
	}
	if err := s.walkObject(true, false, 1, caseSensitiveMaps); err != nil {
		return err
	}
	s.skipWS()
	if s.pos != len(s.data) {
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

func (s *jsonKeyScanner) walkObject(isRoot, caseSensitive bool, depth int, caseSensitiveMaps map[string]bool) error {
	if depth > maxJSONDepth {
		return NewError(CodeInvalidRequest, "JSON nesting exceeds maximum depth")
	}
	s.pos++ // consume '{'
	s.skipWS()
	if s.pos < len(s.data) && s.data[s.pos] == '}' {
		s.pos++
		return nil
	}
	seen := make(map[string]bool)
	for {
		s.skipWS()
		start, end, err := s.scanStringSpan()
		if err != nil {
			return NewError(CodeInvalidRequest, "invalid JSON object key")
		}
		var key string
		if err := json.Unmarshal(s.data[start:end], &key); err != nil {
			return NewError(CodeInvalidRequest, "invalid JSON object key")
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
		s.skipWS()
		if s.pos >= len(s.data) || s.data[s.pos] != ':' {
			return NewError(CodeInvalidRequest, "expected ':' after JSON object key")
		}
		s.pos++
		childCaseSensitive := isRoot && caseSensitiveMaps[key]
		if err := s.walkValue(childCaseSensitive, depth+1, caseSensitiveMaps); err != nil {
			return err
		}
		s.skipWS()
		if s.pos >= len(s.data) {
			return NewError(CodeInvalidRequest, "unterminated JSON object")
		}
		switch s.data[s.pos] {
		case ',':
			s.pos++
		case '}':
			s.pos++
			return nil
		default:
			return NewError(CodeInvalidRequest, "expected end of JSON object")
		}
	}
}

func (s *jsonKeyScanner) walkValue(caseSensitive bool, depth int, caseSensitiveMaps map[string]bool) error {
	if depth > maxJSONDepth {
		return NewError(CodeInvalidRequest, "JSON nesting exceeds maximum depth")
	}
	s.skipWS()
	if s.pos >= len(s.data) {
		return NewError(CodeInvalidRequest, "unexpected end of JSON value")
	}
	switch s.data[s.pos] {
	case '{':
		return s.walkObject(false, caseSensitive, depth, caseSensitiveMaps)
	case '[':
		s.pos++
		s.skipWS()
		if s.pos < len(s.data) && s.data[s.pos] == ']' {
			s.pos++
			return nil
		}
		for {
			if err := s.walkValue(false, depth+1, caseSensitiveMaps); err != nil {
				return err
			}
			s.skipWS()
			if s.pos >= len(s.data) {
				return NewError(CodeInvalidRequest, "unterminated JSON array")
			}
			switch s.data[s.pos] {
			case ',':
				s.pos++
			case ']':
				s.pos++
				return nil
			default:
				return NewError(CodeInvalidRequest, "expected end of JSON array")
			}
		}
	case '"':
		_, _, err := s.scanStringSpan()
		return err
	case '}', ']', ',', ':':
		return NewError(CodeInvalidRequest, "unexpected JSON delimiter")
	default:
		start := s.pos
		for s.pos < len(s.data) {
			switch s.data[s.pos] {
			case ' ', '\t', '\r', '\n', ',', '}', ']', '{', '[', '"', ':':
				if s.pos == start {
					return NewError(CodeInvalidRequest, "unexpected JSON token")
				}
				return nil
			default:
				s.pos++
			}
		}
		return nil
	}
}
