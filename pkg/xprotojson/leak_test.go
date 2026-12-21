package xprotojson_test

import (
	"runtime"
	"testing"

	"github.com/asjard/asjard/v2/pkg/xprotojson"
	"github.com/asjard/asjard/v2/pkg/xprotojson/internal/testpb"
	"google.golang.org/protobuf/encoding/protojson"
)

func heapSnapshot() runtime.MemStats {
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms
}

func TestHeapStableUnderLoad(t *testing.T) {
	msg := &testpb.AllTypes{
		I32:    1,
		Str:    "hello",
		Tags:   []string{"a", "b", "c"},
		Addr:   &testpb.Address{Street: "s", Zip: 1},
		Counts: map[string]int32{"x": 1, "y": 2},
		ById:   map[int64]*testpb.Address{1: {Street: "t"}},
		Child:  &testpb.AllTypes{I32: 2, Tags: []string{"c"}},
	}
	data, err := protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	opts := xprotojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}
	bad := []byte(`{"i32":1,"no_such_field":true}`)

	for i := 0; i < 2000; i++ {
		out := &testpb.AllTypes{}
		_ = xprotojson.Unmarshal(append([]byte(nil), data...), out)
		_, _ = xprotojson.Marshal(out, opts)
		_ = xprotojson.Unmarshal(append([]byte(nil), bad...), &testpb.AllTypes{})
	}
	base := heapSnapshot()

	const rounds = 50000
	var sink int
	for i := 0; i < rounds; i++ {
		buf := make([]byte, len(data))
		copy(buf, data)
		out := &testpb.AllTypes{}
		if err := xprotojson.Unmarshal(buf, out); err != nil {
			t.Fatal(err)
		}
		b, err := xprotojson.Marshal(out, opts)
		if err != nil {
			t.Fatal(err)
		}
		sink += len(b)
		badBuf := make([]byte, len(bad))
		copy(badBuf, bad)
		_ = xprotojson.Unmarshal(badBuf, &testpb.AllTypes{})
	}
	after := heapSnapshot()
	grew := int64(after.HeapAlloc) - int64(base.HeapAlloc)
	t.Logf("sink=%d HeapAlloc delta=%d HeapInuse delta=%d HeapSys delta=%d Sys delta=%d NumGC=%d",
		sink,
		grew,
		int64(after.HeapInuse)-int64(base.HeapInuse),
		int64(after.HeapSys)-int64(base.HeapSys),
		int64(after.Sys)-int64(base.Sys),
		after.NumGC-base.NumGC)
	if grew > 4*1024*1024 {
		t.Fatalf("heap grew too much: %d bytes", grew)
	}
}

func TestReuseMessageNoGrow(t *testing.T) {
	data, err := protojson.Marshal(&testpb.AllTypes{Tags: []string{"a"}, Counts: map[string]int32{"k": 1}})
	if err != nil {
		t.Fatal(err)
	}
	out := &testpb.AllTypes{}
	base := heapSnapshot()
	for i := 0; i < 20000; i++ {
		if err := xprotojson.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
		if len(out.Tags) != 1 || len(out.Counts) != 1 {
			t.Fatalf("reset failed: tags=%v counts=%v", out.Tags, out.Counts)
		}
	}
	after := heapSnapshot()
	grew := int64(after.HeapAlloc) - int64(base.HeapAlloc)
	t.Logf("reuse HeapAlloc delta=%d", grew)
	if grew > 2*1024*1024 {
		t.Fatalf("reuse heap grew too much: %d", grew)
	}
}

func TestFmtUnknownFieldDoesNotRetainBuffer(t *testing.T) {
	// Large buffer; unknown key in the middle. After error, GC should reclaim buffer
	// if UnknownField does not retain the []byte key slice.
	hold := make([][]byte, 0, 100)
	base := heapSnapshot()
	for i := 0; i < 2000; i++ {
		buf := make([]byte, 256*1024)
		for j := range buf {
			buf[j] = 'a'
		}
		// valid-ish JSON with unknown field name referencing bytes inside buf via decoder
		payload := []byte(`{"zzz_unknown":1}`)
		copy(buf, payload)
		err := xprotojson.Unmarshal(buf[:len(payload)], &testpb.Address{})
		if err == nil {
			t.Fatal("expected error")
		}
		if i < 10 {
			hold = append(hold, []byte(err.Error())) // keep error text only
		}
	}
	runtime.KeepAlive(hold)
	after := heapSnapshot()
	grew := int64(after.HeapAlloc) - int64(base.HeapAlloc)
	t.Logf("unknown-field HeapAlloc delta=%d (should be << 2000*256KiB)", grew)
	if grew > 8*1024*1024 {
		t.Fatalf("likely retaining input buffers via errors: grew %d", grew)
	}
}
