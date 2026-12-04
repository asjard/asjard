package xprotojson

import (
	"encoding/base64"
	"errors"
	"math"
	"strconv"
	"unicode/utf8"
)

const hexDigits = "0123456789abcdef"

var errInvalidUTF8 = errors.New("xprotojson: invalid UTF-8 in string")

// AppendName appends the object key for a message field, preceded by a comma
// unless it is the first key. The name is chosen according to useProtoNames.
func AppendName(b []byte, first *bool, useProtoNames bool, protoName, jsonName string) []byte {
	b = appendSeparator(b, first)
	name := jsonName
	if useProtoNames {
		name = protoName
	}
	b = append(b, '"')
	b = append(b, name...)
	return append(b, '"', ':')
}

// AppendKeyString appends a string map key.
func AppendKeyString(b []byte, first *bool, key string) ([]byte, error) {
	b = appendSeparator(b, first)
	b, err := AppendString(b, key)
	if err != nil {
		return b, err
	}
	return append(b, ':'), nil
}

// AppendKeyInt appends a signed integer map key.
func AppendKeyInt(b []byte, first *bool, key int64) []byte {
	b = appendSeparator(b, first)
	b = append(b, '"')
	b = strconv.AppendInt(b, key, 10)
	return append(b, '"', ':')
}

// AppendKeyUint appends an unsigned integer map key.
func AppendKeyUint(b []byte, first *bool, key uint64) []byte {
	b = appendSeparator(b, first)
	b = append(b, '"')
	b = strconv.AppendUint(b, key, 10)
	return append(b, '"', ':')
}

// AppendKeyBool appends a boolean map key.
func AppendKeyBool(b []byte, first *bool, key bool) []byte {
	b = appendSeparator(b, first)
	b = append(b, '"')
	b = strconv.AppendBool(b, key)
	return append(b, '"', ':')
}

// AppendInt appends a 32 bit or 64 bit signed integer as a JSON number.
func AppendInt(b []byte, v int64) []byte {
	return strconv.AppendInt(b, v, 10)
}

// AppendQuotedInt appends a 64 bit signed integer as a JSON string, as protojson does.
func AppendQuotedInt(b []byte, v int64) []byte {
	b = append(b, '"')
	b = strconv.AppendInt(b, v, 10)
	return append(b, '"')
}

// AppendUint appends a 32 bit unsigned integer as a JSON number.
func AppendUint(b []byte, v uint64) []byte {
	return strconv.AppendUint(b, v, 10)
}

// AppendQuotedUint appends a 64 bit unsigned integer as a JSON string, as protojson does.
func AppendQuotedUint(b []byte, v uint64) []byte {
	b = append(b, '"')
	b = strconv.AppendUint(b, v, 10)
	return append(b, '"')
}

// AppendFloat appends a float as a JSON number. bitSize is 32 for float32 and 64 for float64.
// NaN and infinities are appended as the strings "NaN", "Infinity" and "-Infinity".
func AppendFloat(b []byte, v float64, bitSize int) []byte {
	switch {
	case math.IsNaN(v):
		return append(b, `"NaN"`...)
	case math.IsInf(v, 1):
		return append(b, `"Infinity"`...)
	case math.IsInf(v, -1):
		return append(b, `"-Infinity"`...)
	}
	return strconv.AppendFloat(b, v, 'g', -1, bitSize)
}

// AppendBool appends a boolean.
func AppendBool(b []byte, v bool) []byte {
	return strconv.AppendBool(b, v)
}

// AppendString appends a JSON string. It fails if s is not valid UTF-8, as protojson does.
func AppendString(b []byte, s string) ([]byte, error) {
	if !utf8.ValidString(s) {
		return b, errInvalidUTF8
	}
	b = append(b, '"')
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c != '"' && c != '\\' {
			continue
		}
		b = append(b, s[start:i]...)
		switch c {
		case '"':
			b = append(b, '\\', '"')
		case '\\':
			b = append(b, '\\', '\\')
		case '\n':
			b = append(b, '\\', 'n')
		case '\r':
			b = append(b, '\\', 'r')
		case '\t':
			b = append(b, '\\', 't')
		default:
			b = append(b, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xf])
		}
		start = i + 1
	}
	b = append(b, s[start:]...)
	return append(b, '"'), nil
}

// AppendBytes appends bytes as a standard base64 JSON string.
func AppendBytes(b []byte, v []byte) []byte {
	b = append(b, '"')
	b = base64.StdEncoding.AppendEncode(b, v)
	return append(b, '"')
}

// AppendEnum appends an enum value by name, or by number if the value is unknown.
// names is the generated <Enum>_name map.
func AppendEnum(b []byte, v int32, names map[int32]string) []byte {
	if name, ok := names[v]; ok {
		b = append(b, '"')
		b = append(b, name...)
		return append(b, '"')
	}
	return strconv.AppendInt(b, int64(v), 10)
}

// appendSeparator writes a comma before every key except the first one.
// Callers write the opening and closing braces themselves.
func appendSeparator(b []byte, first *bool) []byte {
	if *first {
		*first = false
		return b
	}
	return append(b, ',')
}
