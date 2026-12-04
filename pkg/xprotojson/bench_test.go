package xprotojson_test

import (
	"testing"
	"time"

	"github.com/asjard/asjard/v2/pkg/xprotojson"
	"github.com/asjard/asjard/v2/pkg/xprotojson/internal/testpb"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func timestampFixed() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

// sampleAllTypes returns a representative message covering scalars, enums,
// nested messages, repeated and map fields, optional fields and oneofs.
func sampleAllTypes() *testpb.AllTypes {
	opt := int32(7)
	optStr := "opt"
	optColor := testpb.Color_GREEN
	optBool := true
	return &testpb.AllTypes{
		I32:       -123,
		I64:       1 << 40,
		U32:       4000000000,
		U64:       1 << 63,
		S32:       -9,
		S64:       -9999999999,
		F32:       42,
		F64:       43,
		Sf32:      -44,
		Sf64:      -45,
		Fl:        1.5,
		Db:        2.25,
		Flag:      true,
		Str:       "hello \"world\"\n中文",
		Raw:       []byte("binary-data"),
		Color:     testpb.Color_RED,
		Addr:      &testpb.Address{Street: "main st", Zip: 10001},
		CreatedAt: timestamppb.New(timestampFixed()),
		Tags:      []string{"a", "b", "c"},
		Ids:       []int64{1, 2, 3, 1 << 50},
		Addrs: []*testpb.Address{
			{Street: "one", Zip: 1},
			{Street: "two", Zip: 2},
		},
		Colors: []testpb.Color{testpb.Color_RED, testpb.Color_GREEN},
		Counts: map[string]int32{"x": 1, "y": 2},
		ById: map[int64]*testpb.Address{
			10: {Street: "ten", Zip: 10},
		},
		Flags:         map[bool]string{true: "yes", false: "no"},
		OptI32:        &opt,
		OptStr:        &optStr,
		OptColor:      &optColor,
		OptBool:       &optBool,
		Choice:        &testpb.AllTypes_ChoiceI64{ChoiceI64: 99},
		CamelCaseName: "camel",
		Blobs:         [][]byte{[]byte("a"), []byte("bb")},
		Nums:          map[uint32]uint64{1: 100, 2: 200},
		Child: &testpb.AllTypes{
			I32:  5,
			Tags: []string{"child"},
		},
		Floats:  []float32{1.25, -2.5},
		Doubles: []float64{3.125},
		Nested: &testpb.AllTypes_Nested{
			Kind:  testpb.AllTypes_Nested_KIND_A,
			Inner: &testpb.AllTypes_Nested_Inner{Value: 77},
		},
	}
}

func BenchmarkProtojsonMarshal(b *testing.B) {
	msg := sampleAllTypes()
	opts := protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := opts.Marshal(msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkProtojsonUnmarshal(b *testing.B) {
	data, err := protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}.Marshal(sampleAllTypes())
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := &testpb.AllTypes{}
		if err := protojson.Unmarshal(data, out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGeneratedMarshal(b *testing.B) {
	msg := sampleAllTypes()
	opts := xprotojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := xprotojson.Marshal(msg, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGeneratedUnmarshal(b *testing.B) {
	data, err := protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}.Marshal(sampleAllTypes())
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := &testpb.AllTypes{}
		if err := xprotojson.Unmarshal(data, out); err != nil {
			b.Fatal(err)
		}
	}
}
