package xprotojson

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strconv"
	"unicode/utf8"
)

// maxDepth limits the nesting of objects and arrays, like protojson does.
const maxDepth = 10000

// Decoder is a forward only JSON reader used by generated decoders.
// Null values are reported by TryNull so that callers can leave fields unset.
type Decoder struct {
	data  []byte
	pos   int
	depth int
}

// NewDecoder returns a Decoder reading from b.
func NewDecoder(b []byte) *Decoder {
	d := &Decoder{}
	d.Reset(b)
	return d
}

// Reset prepares d to read from b. Generated UnmarshalJSONFast uses a stack Decoder.
func (d *Decoder) Reset(b []byte) {
	*d = Decoder{data: b}
}

// End reports an error if there is non-space data left after the value.
func (d *Decoder) End() error {
	d.skipSpace()
	if d.pos != len(d.data) {
		return d.errorf("unexpected trailing data")
	}
	return nil
}

// FieldSet records which fields of one object have been decoded, so that duplicate
// fields are rejected as protojson does. Each field, and each oneof, has a slot.
// Init keeps a single word on the stack when n <= 64 to avoid a heap allocation.
type FieldSet struct {
	bits  []uint64
	small [1]uint64
}

// Init prepares s for n slots. Callers should declare FieldSet on the stack.
func (s *FieldSet) Init(n int) {
	s.small[0] = 0
	if n <= 64 {
		s.bits = s.small[:1]
		return
	}
	s.bits = make([]uint64, (n+63)/64)
}

// Mark records that slot has been decoded. It returns an error if the slot was already decoded.
func (s *FieldSet) Mark(slot int, name string) error {
	word, bit := slot/64, uint64(1)<<(slot%64)
	if s.bits[word]&bit != 0 {
		return fmt.Errorf("duplicate field %q", name)
	}
	s.bits[word] |= bit
	return nil
}

// CheckMapKey returns an error if key is already present in m.
func CheckMapKey[K comparable, V any](m map[K]V, key K) error {
	if _, ok := m[key]; ok {
		return fmt.Errorf("duplicate map key %v", key)
	}
	return nil
}

// ErrNullElement is returned for null list and map elements, which protojson does not accept
// except for google.protobuf.Value and google.protobuf.NullValue.
var ErrNullElement = errors.New("null is not a valid list or map element")

// UnknownField returns the error used for object keys that match no field.
func UnknownField(key []byte) error {
	return fmt.Errorf("unknown field %q", key)
}

// TryNull consumes the next value if it is null and reports whether it did.
func (d *Decoder) TryNull() bool {
	d.skipSpace()
	if bytes.HasPrefix(d.data[d.pos:], []byte("null")) {
		d.pos += len("null")
		return true
	}
	return false
}

// ReadObject reads an object and calls fn for every key. fn must consume the value of the key.
// key is a slice of the decoder input and is only valid until fn returns.
func (d *Decoder) ReadObject(fn func(key []byte) error) error {
	if err := d.enter(); err != nil {
		return err
	}
	defer d.leave()
	if err := d.expect('{'); err != nil {
		return err
	}
	if c, ok := d.peek(); ok && c == '}' {
		d.pos++
		return nil
	}
	for {
		key, err := d.readKey()
		if err != nil {
			return err
		}
		if err := d.expect(':'); err != nil {
			return err
		}
		if err := fn(key); err != nil {
			return err
		}
		c, ok := d.peek()
		if !ok {
			return d.errorf("unexpected end of input in object")
		}
		d.pos++
		switch c {
		case ',':
		case '}':
			return nil
		default:
			d.pos--
			return d.errorf("expected ',' or '}'")
		}
	}
}

// ReadArray reads an array and calls fn for every element. fn must consume the element.
func (d *Decoder) ReadArray(fn func() error) error {
	if err := d.enter(); err != nil {
		return err
	}
	defer d.leave()
	if err := d.expect('['); err != nil {
		return err
	}
	if c, ok := d.peek(); ok && c == ']' {
		d.pos++
		return nil
	}
	for {
		if err := fn(); err != nil {
			return err
		}
		c, ok := d.peek()
		if !ok {
			return d.errorf("unexpected end of input in array")
		}
		d.pos++
		switch c {
		case ',':
		case ']':
			return nil
		default:
			d.pos--
			return d.errorf("expected ',' or ']'")
		}
	}
}

// ReadString reads a JSON string. null is read as the empty string.
func (d *Decoder) ReadString() (string, error) {
	if d.TryNull() {
		return "", nil
	}
	return d.readString()
}

// ReadBool reads a boolean. null is read as false.
func (d *Decoder) ReadBool() (bool, error) {
	if d.TryNull() {
		return false, nil
	}
	switch {
	case d.literal("true"):
		return true, nil
	case d.literal("false"):
		return false, nil
	}
	return false, d.errorf("expected boolean")
}

// ReadInt32 reads a 32 bit signed integer from a number or a string.
func (d *Decoder) ReadInt32() (int32, error) {
	v, err := d.readInt(32)
	return int32(v), err
}

// ReadInt64 reads a 64 bit signed integer from a number or a string.
func (d *Decoder) ReadInt64() (int64, error) {
	return d.readInt(64)
}

// ReadUint32 reads a 32 bit unsigned integer from a number or a string.
func (d *Decoder) ReadUint32() (uint32, error) {
	v, err := d.readUint(32)
	return uint32(v), err
}

// ReadUint64 reads a 64 bit unsigned integer from a number or a string.
func (d *Decoder) ReadUint64() (uint64, error) {
	return d.readUint(64)
}

// ReadFloat32 reads a float from a number or from "NaN", "Infinity" and "-Infinity".
func (d *Decoder) ReadFloat32() (float32, error) {
	v, err := d.readFloat(32)
	return float32(v), err
}

// ReadFloat64 reads a double from a number or from "NaN", "Infinity" and "-Infinity".
func (d *Decoder) ReadFloat64() (float64, error) {
	return d.readFloat(64)
}

// ReadBytes reads base64 encoded bytes. Standard and URL encodings, with or without padding, are accepted.
func (d *Decoder) ReadBytes() ([]byte, error) {
	if d.TryNull() {
		return nil, nil
	}
	s, err := d.readString()
	if err != nil {
		return nil, err
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding,
	} {
		if out, err := enc.DecodeString(s); err == nil {
			return out, nil
		}
	}
	return nil, d.errorf("invalid base64 bytes")
}

// ReadEnum reads an enum value by name or by number. names is the generated <Enum>_value map.
// Unknown names are errors, unknown numbers are accepted, as protojson does.
func ReadEnum(d *Decoder, names map[string]int32) (int32, error) {
	if d.TryNull() {
		return 0, nil
	}
	if c, ok := d.peek(); ok && c == '"' {
		name, err := d.readString()
		if err != nil {
			return 0, err
		}
		v, ok := names[name]
		if !ok {
			return 0, d.errorf("unknown enum value %q", name)
		}
		return v, nil
	}
	v, err := d.readInt(32)
	return int32(v), err
}

// ParseInt32Key parses an int32 map key.
func ParseInt32Key(k []byte) (int32, error) {
	v, err := strconv.ParseInt(string(k), 10, 32)
	return int32(v), keyError(k, err)
}

// ParseInt64Key parses an int64 map key.
func ParseInt64Key(k []byte) (int64, error) {
	v, err := strconv.ParseInt(string(k), 10, 64)
	return v, keyError(k, err)
}

// ParseUint32Key parses a uint32 map key.
func ParseUint32Key(k []byte) (uint32, error) {
	v, err := strconv.ParseUint(string(k), 10, 32)
	return uint32(v), keyError(k, err)
}

// ParseUint64Key parses a uint64 map key.
func ParseUint64Key(k []byte) (uint64, error) {
	v, err := strconv.ParseUint(string(k), 10, 64)
	return v, keyError(k, err)
}

// ParseBoolKey parses a bool map key, which must be "true" or "false".
func ParseBoolKey(k []byte) (bool, error) {
	switch string(k) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("invalid bool map key %q", k)
}

func keyError(k []byte, err error) error {
	if err != nil {
		return fmt.Errorf("invalid map key %q: %w", k, err)
	}
	return nil
}

func (d *Decoder) readInt(bitSize int) (int64, error) {
	if d.TryNull() {
		return 0, nil
	}
	tok, err := d.numberOrQuoted()
	if err != nil {
		return 0, err
	}
	canon, ok := canonicalInteger(tok)
	if !ok {
		return 0, d.errorf("invalid int%d value %q", bitSize, tok)
	}
	v, err := strconv.ParseInt(canon, 10, bitSize)
	if err != nil {
		return 0, d.errorf("invalid int%d value %q", bitSize, tok)
	}
	return v, nil
}

func (d *Decoder) readUint(bitSize int) (uint64, error) {
	if d.TryNull() {
		return 0, nil
	}
	tok, err := d.numberOrQuoted()
	if err != nil {
		return 0, err
	}
	canon, ok := canonicalInteger(tok)
	if !ok {
		return 0, d.errorf("invalid uint%d value %q", bitSize, tok)
	}
	v, err := strconv.ParseUint(canon, 10, bitSize)
	if err != nil {
		return 0, d.errorf("invalid uint%d value %q", bitSize, tok)
	}
	return v, nil
}

func (d *Decoder) readFloat(bitSize int) (float64, error) {
	if d.TryNull() {
		return 0, nil
	}
	if c, ok := d.peek(); ok && c == '"' {
		s, err := d.readString()
		if err != nil {
			return 0, err
		}
		switch s {
		case "NaN":
			return math.NaN(), nil
		case "Infinity":
			return math.Inf(1), nil
		case "-Infinity":
			return math.Inf(-1), nil
		}
		v, err := strconv.ParseFloat(s, bitSize)
		if err != nil {
			return 0, d.errorf("invalid float value %q", s)
		}
		return v, nil
	}
	tok := d.numberToken()
	v, err := strconv.ParseFloat(tok, bitSize)
	if err != nil {
		return 0, d.errorf("invalid float value %q", tok)
	}
	return v, nil
}

// numberOrQuoted reads a number token, or a string whose content is a number.
func (d *Decoder) numberOrQuoted() (string, error) {
	if c, ok := d.peek(); ok && c == '"' {
		return d.readString()
	}
	tok := d.numberToken()
	if tok == "" {
		return "", d.errorf("expected number")
	}
	return tok, nil
}

// numberToken consumes a JSON number that follows the JSON grammar and returns its text.
// It returns "" and consumes nothing if the input does not start with a valid number.
func (d *Decoder) numberToken() string {
	d.skipSpace()
	start := d.pos
	end := scanNumber(d.data, start)
	if end < 0 {
		return ""
	}
	d.pos = end
	return string(d.data[start:end])
}

// scanNumber returns the index after the JSON number starting at i, or -1 if there is no valid number.
func scanNumber(data []byte, i int) int {
	if i < len(data) && data[i] == '-' {
		i++
	}
	switch {
	case i < len(data) && data[i] == '0':
		i++
	case i < len(data) && data[i] >= '1' && data[i] <= '9':
		i = skipDigits(data, i)
	default:
		return -1
	}
	if i < len(data) && data[i] == '.' {
		if i = scanRequiredDigits(data, i+1); i < 0 {
			return -1
		}
	}
	if i < len(data) && (data[i] == 'e' || data[i] == 'E') {
		if i = scanExponent(data, i+1); i < 0 {
			return -1
		}
	}
	return i
}

// scanExponent scans the optional sign and digits of an exponent starting at i.
func scanExponent(data []byte, i int) int {
	if i < len(data) && (data[i] == '+' || data[i] == '-') {
		i++
	}
	return scanRequiredDigits(data, i)
}

// scanRequiredDigits returns the index after one or more digits starting at i, or -1 if there are none.
func scanRequiredDigits(data []byte, i int) int {
	next := skipDigits(data, i)
	if next == i {
		return -1
	}
	return next
}

// skipDigits returns the index after the run of decimal digits starting at i.
func skipDigits(data []byte, i int) int {
	for i < len(data) && data[i] >= '0' && data[i] <= '9' {
		i++
	}
	return i
}

// readKey reads an object key. On the common unescaped path it returns a slice of
// the input buffer with no allocation; the slice is only valid until the next
// decoder read. Escaped keys fall back to a copied string.
func (d *Decoder) readKey() ([]byte, error) {
	d.skipSpace()
	if d.pos >= len(d.data) || d.data[d.pos] != '"' {
		return nil, d.errorf("expected string")
	}
	start := d.pos + 1
	for i := start; i < len(d.data); i++ {
		c := d.data[i]
		if c == '"' {
			key := d.data[start:i]
			if !utf8.Valid(key) {
				return nil, d.errorf("invalid UTF-8 in string")
			}
			d.pos = i + 1
			return key, nil
		}
		if c == '\\' || c < 0x20 {
			break
		}
	}
	s, err := d.readEscapedString(start)
	if err != nil {
		return nil, err
	}
	return []byte(s), nil
}

// readString reads a JSON string and unescapes it.
func (d *Decoder) readString() (string, error) {
	d.skipSpace()
	if d.pos >= len(d.data) || d.data[d.pos] != '"' {
		return "", d.errorf("expected string")
	}
	start := d.pos + 1
	// Fast path: no escapes.
	for i := start; i < len(d.data); i++ {
		c := d.data[i]
		if c == '"' {
			d.pos = i + 1
			s := string(d.data[start:i])
			if !utf8.ValidString(s) {
				return "", d.errorf("invalid UTF-8 in string")
			}
			return s, nil
		}
		if c == '\\' || c < 0x20 {
			break
		}
	}
	return d.readEscapedString(start)
}

func (d *Decoder) readEscapedString(i int) (string, error) {
	buf := make([]byte, 0, 32)
	for i < len(d.data) {
		c := d.data[i]
		switch {
		case c == '"':
			d.pos = i + 1
			if !utf8.Valid(buf) {
				return "", d.errorf("invalid UTF-8 in string")
			}
			return string(buf), nil
		case c < 0x20:
			return "", d.errorf("control character in string")
		case c != '\\':
			buf = append(buf, c)
			i++
		default:
			var err error
			buf, i, err = d.unescape(buf, i)
			if err != nil {
				return "", err
			}
		}
	}
	return "", d.errorf("unterminated string")
}

// unescape decodes the escape sequence starting with the backslash at data[i],
// appends the result to buf and returns the index after the sequence.
func (d *Decoder) unescape(buf []byte, i int) ([]byte, int, error) {
	if i+1 >= len(d.data) {
		return buf, i, d.errorf("unterminated string")
	}
	esc := d.data[i+1]
	switch esc {
	case '"', '\\', '/':
		return append(buf, esc), i + 2, nil
	case 'b':
		return append(buf, '\b'), i + 2, nil
	case 'f':
		return append(buf, '\f'), i + 2, nil
	case 'n':
		return append(buf, '\n'), i + 2, nil
	case 'r':
		return append(buf, '\r'), i + 2, nil
	case 't':
		return append(buf, '\t'), i + 2, nil
	}
	if esc != 'u' {
		return buf, i, d.errorf("invalid escape sequence")
	}
	r, ok := hex4(d.data, i+2)
	if !ok {
		return buf, i, d.errorf("invalid unicode escape")
	}
	i += 6
	if utf16Surrogate(r) {
		// A high surrogate must be followed by a low surrogate escape to form one rune.
		// Lone surrogates are rejected, as protojson does.
		low, ok := hex4Escape(d.data, i)
		if !ok || r >= 0xDC00 || low < 0xDC00 || low > 0xDFFF {
			return buf, i, d.errorf("invalid unicode surrogate pair")
		}
		r = (r-0xD800)<<10 + (low - 0xDC00) + 0x10000
		i += 6
	}
	return utf8.AppendRune(buf, r), i, nil
}

func utf16Surrogate(r rune) bool {
	return r >= 0xD800 && r <= 0xDFFF
}

// hex4Escape parses a "\uXXXX" sequence starting at i.
func hex4Escape(data []byte, i int) (rune, bool) {
	if i+1 >= len(data) || data[i] != '\\' || data[i+1] != 'u' {
		return 0, false
	}
	return hex4(data, i+2)
}

func hex4(data []byte, i int) (rune, bool) {
	if i+4 > len(data) {
		return 0, false
	}
	var r rune
	for _, c := range data[i : i+4] {
		var v byte
		switch {
		case c >= '0' && c <= '9':
			v = c - '0'
		case c >= 'a' && c <= 'f':
			v = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			v = c - 'A' + 10
		default:
			return 0, false
		}
		r = r<<4 | rune(v)
	}
	return r, true
}

// RawValue consumes the next value and returns its JSON text.
func (d *Decoder) RawValue() ([]byte, error) {
	d.skipSpace()
	start := d.pos
	if err := d.skipValue(); err != nil {
		return nil, err
	}
	return d.data[start:d.pos], nil
}

func (d *Decoder) skipValue() error {
	if err := d.enter(); err != nil {
		return err
	}
	defer d.leave()
	c, ok := d.peek()
	if !ok {
		return d.errorf("unexpected end of input")
	}
	switch c {
	case '{':
		return d.ReadObject(func([]byte) error { return d.skipValue() })
	case '[':
		return d.ReadArray(d.skipValue)
	case '"':
		_, err := d.readString()
		return err
	case 't', 'f', 'n':
		for _, lit := range []string{"true", "false", "null"} {
			if d.literal(lit) {
				return nil
			}
		}
		return d.errorf("invalid literal")
	}
	if d.numberToken() == "" {
		return d.errorf("unexpected character %q", c)
	}
	return nil
}

func (d *Decoder) literal(s string) bool {
	d.skipSpace()
	if bytes.HasPrefix(d.data[d.pos:], []byte(s)) {
		d.pos += len(s)
		return true
	}
	return false
}

func (d *Decoder) enter() error {
	d.depth++
	if d.depth > maxDepth {
		return d.errorf("exceeded max depth %d", maxDepth)
	}
	return nil
}

func (d *Decoder) leave() {
	d.depth--
}

func (d *Decoder) skipSpace() {
	for d.pos < len(d.data) {
		switch d.data[d.pos] {
		case ' ', '\t', '\n', '\r':
			d.pos++
		default:
			return
		}
	}
}

func (d *Decoder) peek() (byte, bool) {
	d.skipSpace()
	if d.pos >= len(d.data) {
		return 0, false
	}
	return d.data[d.pos], true
}

func (d *Decoder) expect(c byte) error {
	d.skipSpace()
	if d.pos >= len(d.data) || d.data[d.pos] != c {
		return d.errorf("expected %q", c)
	}
	d.pos++
	return nil
}

func (d *Decoder) errorf(format string, args ...any) error {
	return fmt.Errorf("%s at offset %d", fmt.Sprintf(format, args...), d.pos)
}
