package xprotojson_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/asjard/asjard/v2/pkg/xprotojson"
	"github.com/asjard/asjard/v2/pkg/xprotojson/internal/testpb"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/structpb"
)

// optionSets are the marshal options used by the framework: the REST writer uses
// UseProtoNames and EmitUnpopulated, MCP uses the protojson defaults.
var optionSets = []xprotojson.MarshalOptions{
	{},
	{UseProtoNames: true},
	{EmitUnpopulated: true},
	{UseProtoNames: true, EmitUnpopulated: true},
}

// sameJSON reports whether a and b decode to the same JSON value.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("invalid json %s: %v", a, err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("invalid json %s: %v", b, err)
	}
	return reflect.DeepEqual(x, y)
}

func protojsonMarshal(t *testing.T, m proto.Message, opts xprotojson.MarshalOptions) []byte {
	t.Helper()
	b, err := protojson.MarshalOptions{
		UseProtoNames:   opts.UseProtoNames,
		EmitUnpopulated: opts.EmitUnpopulated,
	}.Marshal(m)
	if err != nil {
		t.Fatalf("protojson marshal: %v", err)
	}
	return b
}

func testMessages() map[string]proto.Message {
	return map[string]proto.Message{
		"empty":  &testpb.AllTypes{},
		"sample": sampleAllTypes(),
		"address": &testpb.Address{
			Street: "a\"b\\c\n\u00e9\U0001F600",
			Zip:    -1,
		},
		"nested_only": &testpb.AllTypes{
			Nested: &testpb.AllTypes_Nested{},
		},
		"oneof_str": &testpb.AllTypes{
			Choice: &testpb.AllTypes_ChoiceStr{ChoiceStr: ""},
		},
		"oneof_addr_nil": &testpb.AllTypes{
			Choice: &testpb.AllTypes_ChoiceAddr{},
		},
		"floats": &testpb.AllTypes{
			Floats:  []float32{float32(0.1), 1e30, -0.0001},
			Doubles: []float64{1e-300, 123456789.125},
			Db:      3.5e100,
		},
	}
}

func TestMarshalMatchesProtojson(t *testing.T) {
	for name, msg := range testMessages() {
		for _, opts := range optionSets {
			t.Run(name, func(t *testing.T) {
				got, err := xprotojson.Marshal(msg, opts)
				if err != nil {
					t.Fatalf("marshal: %v", err)
				}
				want := protojsonMarshal(t, msg, opts)
				if !sameJSON(t, got, want) {
					t.Fatalf("opts %+v\n got: %s\nwant: %s", opts, got, want)
				}
			})
		}
	}
}

func TestUnmarshalProtojsonOutput(t *testing.T) {
	for name, msg := range testMessages() {
		for _, opts := range optionSets {
			t.Run(name, func(t *testing.T) {
				data := protojsonMarshal(t, msg, opts)
				got := msg.ProtoReflect().New().Interface()
				if err := xprotojson.Unmarshal(data, got); err != nil {
					t.Fatalf("unmarshal %s: %v", data, err)
				}
				want := msg.ProtoReflect().New().Interface()
				if err := protojson.Unmarshal(data, want); err != nil {
					t.Fatalf("protojson unmarshal: %v", err)
				}
				if !proto.Equal(got, want) {
					t.Fatalf("decoded mismatch for %s\n got: %v\nwant: %v", data, got, want)
				}
			})
		}
	}
}

func TestUnmarshalHandwrittenJSON(t *testing.T) {
	cases := map[string]string{
		"int64 as number":      `{"i64": 12}`,
		"int64 as string":      `{"i64": "12"}`,
		"uint64 as string":     `{"u64": "18446744073709551615"}`,
		"enum by number":       `{"color": 2}`,
		"enum unknown number":  `{"color": 99}`,
		"enum by name":         `{"color": "GREEN"}`,
		"null scalar":          `{"i32": null, "str": null}`,
		"null message":         `{"addr": null}`,
		"null list":            `{"tags": null}`,
		"null map":             `{"counts": null}`,
		"nan float":            `{"fl": "NaN", "db": "-Infinity"}`,
		"infinity":             `{"db": "Infinity"}`,
		"float exponent":       `{"db": 1.5e10}`,
		"bytes std":            `{"raw": "aGVsbG8="}`,
		"bytes url":            `{"raw": "_-8"}`,
		"bytes raw":            `{"raw": "aGVsbG8"}`,
		"unicode escape":       `{"str": "\u00e9\u4e2d\ud83d\ude00"}`,
		"escapes":              `{"str": "a\"b\\c\/d\b\f\n\r\t"}`,
		"proto name":           `{"camel_case_name": "x"}`,
		"json name":            `{"camelCaseName": "x"}`,
		"map int key":          `{"by_id": {"10": {"street": "s"}}}`,
		"map bool key":         `{"flags": {"true": "t", "false": "f"}}`,
		"map uint key":         `{"nums": {"1": "2"}}`,
		"repeated mixed":       `{"ids": [1, "2", 3]}`,
		"nested":               `{"nested": {"kind": "KIND_A", "inner": {"value": "5"}}}`,
		"timestamp fallback":   `{"created_at": "2026-01-02T03:04:05Z"}`,
		"self recursion":       `{"child": {"child": {"i32": 1}}}`,
		"empty object":         `{}`,
		"whitespace":           " \n{ \"i32\" :\t 1 }\r\n",
		"oneof member":         `{"choice_i64": "9"}`,
		"optional false":       `{"opt_bool": false, "opt_i32": 0}`,
		"unknown enum name ok": `{"color": "COLOR_UNSPECIFIED"}`,
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			got := &testpb.AllTypes{}
			if err := xprotojson.Unmarshal([]byte(input), got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			want := &testpb.AllTypes{}
			if err := protojson.Unmarshal([]byte(input), want); err != nil {
				t.Fatalf("protojson unmarshal: %v", err)
			}
			if !proto.Equal(got, want) {
				t.Fatalf("decoded mismatch\n got: %v\nwant: %v", got, want)
			}
		})
	}
}

func TestUnmarshalErrorsMatchProtojson(t *testing.T) {
	cases := map[string]string{
		"unknown field":           `{"nope": 1}`,
		"string for int":          `{"i32": "abc"}`,
		"int32 overflow":          `{"i32": 4294967296}`,
		"bool for string":         `{"str": true}`,
		"bad enum name":           `{"color": "PURPLE"}`,
		"bad base64":              `{"raw": "!!!"}`,
		"array for message":       `{"addr": []}`,
		"object for list":         `{"tags": {}}`,
		"trailing data":           `{} {}`,
		"truncated":               `{"i32": 1`,
		"bad map key":             `{"by_id": {"x": {}}}`,
		"bad float":               `{"db": "abc"}`,
		"control char":            "{\"str\": \"a\tb\"}",
		"invalid escape":          `{"str": "\q"}`,
		"unterminated string":     `{"str": "abc`,
		"empty input":             ``,
		"fraction without digits": `{"db": 1.}`,
		"exponent without digits": `{"db": 1e}`,
		"fraction in int":         `{"i32": 1.5}`,
		"leading zero":            `{"i32": 01}`,
		"not object":              `[]`,
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			err := xprotojson.Unmarshal([]byte(input), &testpb.AllTypes{})
			perr := protojson.Unmarshal([]byte(input), &testpb.AllTypes{})
			if (err == nil) != (perr == nil) {
				t.Fatalf("error mismatch: got %v, protojson %v", err, perr)
			}
		})
	}
}

func TestMarshalNilMessage(t *testing.T) {
	var m *testpb.Address
	got, err := xprotojson.AppendMessage(nil, m, xprotojson.MarshalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "null" {
		t.Fatalf("got %s, want null", got)
	}
}

func TestFallbackWithoutGeneratedCode(t *testing.T) {
	// structpb and anypb do not have generated JSON code and use protojson.
	s, err := structpb.NewStruct(map[string]any{"a": "b", "n": 1.5})
	if err != nil {
		t.Fatal(err)
	}
	b, err := xprotojson.Marshal(s, xprotojson.MarshalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := &structpb.Struct{}
	if err := xprotojson.Unmarshal(b, got); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(s, got) {
		t.Fatalf("round trip mismatch: %s", b)
	}

	any1, err := anypb.New(s)
	if err != nil {
		t.Fatal(err)
	}
	msg := &testpb.AllTypes{}
	if err := xprotojson.Unmarshal([]byte(`{"i32": 3}`), msg); err != nil {
		t.Fatal(err)
	}
	if _, err := xprotojson.Marshal(any1, xprotojson.MarshalOptions{}); err != nil {
		t.Fatalf("marshal any: %v", err)
	}
}

func TestMarshalInvalidUTF8Fails(t *testing.T) {
	msg := &testpb.Address{Street: "\xff"}
	if _, err := xprotojson.Marshal(msg, xprotojson.MarshalOptions{}); err == nil {
		t.Fatal("expected error for invalid UTF-8")
	}
	if _, err := protojson.Marshal(msg); err == nil {
		t.Fatal("protojson should also fail for invalid UTF-8")
	}
}

func TestRoundTrip(t *testing.T) {
	for name, msg := range testMessages() {
		t.Run(name, func(t *testing.T) {
			data, err := xprotojson.Marshal(msg, xprotojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true})
			if err != nil {
				t.Fatal(err)
			}
			got := msg.ProtoReflect().New().Interface()
			if err := xprotojson.Unmarshal(data, got); err != nil {
				t.Fatalf("unmarshal %s: %v", data, err)
			}
			if !proto.Equal(msg, got) {
				t.Fatalf("round trip mismatch\n got: %v\nwant: %v", got, msg)
			}
		})
	}
}

func TestMarshalDeterministicShape(t *testing.T) {
	// The object must start and end with braces even when every field is unset.
	b, err := xprotojson.Marshal(&testpb.Address{}, xprotojson.MarshalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(b)) != "{}" {
		t.Fatalf("got %s, want {}", b)
	}
}

// FuzzUnmarshalMatchesProtojson checks that the generated decoder accepts the same
// inputs as protojson and produces equal messages for them.
func FuzzUnmarshalMatchesProtojson(f *testing.F) {
	for _, msg := range testMessages() {
		for _, opts := range optionSets {
			data, err := protojson.MarshalOptions{
				UseProtoNames:   opts.UseProtoNames,
				EmitUnpopulated: opts.EmitUnpopulated,
			}.Marshal(msg)
			if err != nil {
				f.Fatal(err)
			}
			f.Add(data)
		}
	}
	f.Add([]byte(`{"str": "\ud83d\ude00", "raw": "_-8", "fl": "NaN"}`))
	f.Add([]byte(`{"counts": {"a": 1}, "flags": {"true": "x"}, "choice_i64": "3"}`))

	f.Fuzz(func(t *testing.T, data []byte) {
		got := &testpb.AllTypes{}
		err := xprotojson.Unmarshal(data, got)
		if !json.Valid(data) {
			// protojson is lenient with some malformed numbers; the generated
			// decoder must reject all invalid JSON.
			if err == nil {
				t.Fatalf("invalid json accepted: %q", data)
			}
			return
		}
		want := &testpb.AllTypes{}
		perr := protojson.Unmarshal(data, want)
		if (err == nil) != (perr == nil) {
			t.Fatalf("error mismatch for %q: got %v, protojson %v", data, err, perr)
		}
		if err == nil && !proto.Equal(got, want) {
			t.Fatalf("decoded mismatch for %q\n got: %v\nwant: %v", data, got, want)
		}
	})
}

// FuzzMarshalMatchesProtojson checks that the generated encoder produces JSON with the same
// meaning as protojson for every message that protojson can decode.
func FuzzMarshalMatchesProtojson(f *testing.F) {
	for _, msg := range testMessages() {
		data, err := protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}.Marshal(msg)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		msg := &testpb.AllTypes{}
		if err := protojson.Unmarshal(data, msg); err != nil {
			return
		}
		for _, opts := range optionSets {
			got, err := xprotojson.Marshal(msg, opts)
			if err != nil {
				t.Fatalf("marshal %+v: %v", opts, err)
			}
			want := protojsonMarshal(t, msg, opts)
			if !sameJSON(t, got, want) {
				t.Fatalf("opts %+v\n got: %s\nwant: %s", opts, got, want)
			}
		}
	})
}
