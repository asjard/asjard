package xprotojson

import (
	"errors"
	"strconv"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// ErrNotExtension is returned by DecodeExtension when key is not an extension name.
// Callers then report it as an unknown field.
var ErrNotExtension = errors.New("xprotojson: not an extension field")

// AppendExtensions appends the populated extensions of m.
// protojson does not emit extensions that are not set.
func AppendExtensions(b []byte, first *bool, m proto.Message, opts MarshalOptions) ([]byte, error) {
	if m == nil || !m.ProtoReflect().IsValid() {
		return b, nil
	}
	mr := m.ProtoReflect()
	if mr.Descriptor().ExtensionRanges().Len() == 0 {
		return b, nil
	}
	var err error
	mr.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if !fd.IsExtension() {
			return true
		}
		b = appendExtensionName(b, first, fd)
		b, err = appendFieldValue(b, v, fd, opts)
		return err == nil
	})
	return b, err
}

func appendExtensionName(b []byte, first *bool, fd protoreflect.FieldDescriptor) []byte {
	b = appendSeparator(b, first)
	b = append(b, '"', '[')
	b = append(b, fd.FullName()...)
	return append(b, ']', '"', ':')
}

// DecodeExtension decodes the value of an extension named by key into m.
// seen records extension numbers already decoded in this object.
func DecodeExtension(d *Decoder, m proto.Message, key string, seen map[int32]struct{}) error {
	name, ok := extensionName(key)
	if !ok {
		return ErrNotExtension
	}
	fd, err := findExtension(m.ProtoReflect().Descriptor(), name)
	if err != nil {
		return err
	}
	num := int32(fd.Number())
	if _, dup := seen[num]; dup {
		return UnknownField(key)
	}
	seen[num] = struct{}{}
	if d.TryNull() {
		return nil
	}
	return setExtension(d, m.ProtoReflect(), fd)
}

func extensionName(key string) (protoreflect.FullName, bool) {
	if len(key) < 3 || key[0] != '[' || key[len(key)-1] != ']' {
		return "", false
	}
	return protoreflect.FullName(key[1 : len(key)-1]), true
}

func findExtension(md protoreflect.MessageDescriptor, name protoreflect.FullName) (protoreflect.FieldDescriptor, error) {
	xt, err := protoregistry.GlobalTypes.FindExtensionByName(name)
	if err != nil {
		return nil, UnknownField(string(name))
	}
	fd := xt.TypeDescriptor()
	if fd.ContainingMessage().FullName() != md.FullName() || !md.ExtensionRanges().Has(fd.Number()) {
		return nil, UnknownField(string(name))
	}
	return fd, nil
}

func setExtension(d *Decoder, m protoreflect.Message, fd protoreflect.FieldDescriptor) error {
	if fd.IsList() {
		return readList(d, m.Mutable(fd).List(), fd)
	}
	if fd.IsMap() {
		return readMap(d, m.Mutable(fd).Map(), fd)
	}
	v, err := readSingular(d, fd)
	if err != nil {
		return err
	}
	m.Set(fd, v)
	return nil
}

func readList(d *Decoder, list protoreflect.List, fd protoreflect.FieldDescriptor) error {
	return d.ReadArray(func() error {
		if d.TryNull() {
			return ErrNullElement
		}
		v, err := readSingular(d, fd)
		if err != nil {
			return err
		}
		list.Append(v)
		return nil
	})
}

func readMap(d *Decoder, mmap protoreflect.Map, fd protoreflect.FieldDescriptor) error {
	keyKind := fd.MapKey().Kind()
	valDesc := fd.MapValue()
	return d.ReadObject(func(k string) error {
		key, err := reflectMapKey(k, keyKind)
		if err != nil {
			return err
		}
		if mmap.Has(key) {
			return UnknownField(k)
		}
		if d.TryNull() {
			return ErrNullElement
		}
		v, err := readSingular(d, valDesc)
		if err != nil {
			return err
		}
		mmap.Set(key, v)
		return nil
	})
}

func reflectMapKey(k string, kind protoreflect.Kind) (protoreflect.MapKey, error) {
	switch kind {
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(k).MapKey(), nil
	case protoreflect.BoolKind:
		v, err := ParseBoolKey(k)
		return protoreflect.ValueOfBool(v).MapKey(), err
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		v, err := ParseInt32Key(k)
		return protoreflect.ValueOfInt32(v).MapKey(), err
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		v, err := ParseInt64Key(k)
		return protoreflect.ValueOfInt64(v).MapKey(), err
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		v, err := ParseUint32Key(k)
		return protoreflect.ValueOfUint32(v).MapKey(), err
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		v, err := ParseUint64Key(k)
		return protoreflect.ValueOfUint64(v).MapKey(), err
	default:
		return protoreflect.MapKey{}, UnknownField(k)
	}
}

func readSingular(d *Decoder, fd protoreflect.FieldDescriptor) (protoreflect.Value, error) {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		v, err := d.ReadBool()
		return protoreflect.ValueOfBool(v), err
	case protoreflect.StringKind:
		v, err := d.ReadString()
		return protoreflect.ValueOfString(v), err
	case protoreflect.BytesKind:
		v, err := d.ReadBytes()
		return protoreflect.ValueOfBytes(v), err
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		v, err := d.ReadInt32()
		return protoreflect.ValueOfInt32(v), err
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		v, err := d.ReadInt64()
		return protoreflect.ValueOfInt64(v), err
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		v, err := d.ReadUint32()
		return protoreflect.ValueOfUint32(v), err
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		v, err := d.ReadUint64()
		return protoreflect.ValueOfUint64(v), err
	case protoreflect.FloatKind:
		v, err := d.ReadFloat32()
		return protoreflect.ValueOfFloat32(v), err
	case protoreflect.DoubleKind:
		v, err := d.ReadFloat64()
		return protoreflect.ValueOfFloat64(v), err
	case protoreflect.EnumKind:
		return readEnum(d, fd.Enum())
	case protoreflect.MessageKind, protoreflect.GroupKind:
		mt, err := protoregistry.GlobalTypes.FindMessageByName(fd.Message().FullName())
		if err != nil {
			return protoreflect.Value{}, err
		}
		msg := mt.New().Interface()
		if err := DecodeMessage(d, msg); err != nil {
			return protoreflect.Value{}, err
		}
		return protoreflect.ValueOfMessage(msg.ProtoReflect()), nil
	default:
		return protoreflect.Value{}, UnknownField(string(fd.FullName()))
	}
}

func readEnum(d *Decoder, ed protoreflect.EnumDescriptor) (protoreflect.Value, error) {
	if d.TryNull() {
		return protoreflect.ValueOfEnum(0), nil
	}
	if c, ok := d.peek(); ok && c == '"' {
		name, err := d.readString()
		if err != nil {
			return protoreflect.Value{}, err
		}
		ev := ed.Values().ByName(protoreflect.Name(name))
		if ev == nil {
			return protoreflect.Value{}, UnknownField(name)
		}
		return protoreflect.ValueOfEnum(ev.Number()), nil
	}
	n, err := d.ReadInt32()
	if err != nil {
		return protoreflect.Value{}, err
	}
	return protoreflect.ValueOfEnum(protoreflect.EnumNumber(n)), nil
}

func appendFieldValue(b []byte, v protoreflect.Value, fd protoreflect.FieldDescriptor, opts MarshalOptions) ([]byte, error) {
	switch {
	case fd.IsList():
		return appendReflectList(b, v.List(), fd, opts)
	case fd.IsMap():
		return appendReflectMap(b, v.Map(), fd, opts)
	default:
		return appendSingular(b, v, fd, opts)
	}
}

func appendReflectList(b []byte, list protoreflect.List, fd protoreflect.FieldDescriptor, opts MarshalOptions) ([]byte, error) {
	b = append(b, '[')
	var err error
	for i := 0; i < list.Len(); i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b, err = appendSingular(b, list.Get(i), fd, opts)
		if err != nil {
			return b, err
		}
	}
	return append(b, ']'), nil
}

func appendReflectMap(b []byte, mmap protoreflect.Map, fd protoreflect.FieldDescriptor, opts MarshalOptions) ([]byte, error) {
	b = append(b, '{')
	first := true
	var err error
	mmap.Range(func(k protoreflect.MapKey, v protoreflect.Value) bool {
		b, err = appendMapKey(b, &first, k, fd.MapKey().Kind())
		if err != nil {
			return false
		}
		b, err = appendSingular(b, v, fd.MapValue(), opts)
		return err == nil
	})
	if err != nil {
		return b, err
	}
	return append(b, '}'), nil
}

func appendMapKey(b []byte, first *bool, k protoreflect.MapKey, kind protoreflect.Kind) ([]byte, error) {
	switch kind {
	case protoreflect.StringKind:
		return AppendKeyString(b, first, k.String())
	case protoreflect.BoolKind:
		return AppendKeyBool(b, first, k.Bool()), nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind,
		protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return AppendKeyInt(b, first, k.Int()), nil
	default:
		return AppendKeyUint(b, first, k.Uint()), nil
	}
}

func appendSingular(b []byte, v protoreflect.Value, fd protoreflect.FieldDescriptor, opts MarshalOptions) ([]byte, error) {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return AppendBool(b, v.Bool()), nil
	case protoreflect.StringKind:
		return AppendString(b, v.String())
	case protoreflect.BytesKind:
		return AppendBytes(b, v.Bytes()), nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return AppendInt(b, v.Int()), nil
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return AppendQuotedInt(b, v.Int()), nil
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return AppendUint(b, v.Uint()), nil
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return AppendQuotedUint(b, v.Uint()), nil
	case protoreflect.FloatKind:
		return AppendFloat(b, v.Float(), 32), nil
	case protoreflect.DoubleKind:
		return AppendFloat(b, v.Float(), 64), nil
	case protoreflect.EnumKind:
		return appendEnumValue(b, v.Enum(), fd.Enum()), nil
	case protoreflect.MessageKind, protoreflect.GroupKind:
		if !v.IsValid() || !v.Message().IsValid() {
			mt, err := protoregistry.GlobalTypes.FindMessageByName(fd.Message().FullName())
			if err != nil {
				return b, err
			}
			return AppendMessage(b, mt.New().Interface(), opts)
		}
		return AppendMessage(b, v.Message().Interface(), opts)
	default:
		return b, UnknownField(string(fd.FullName()))
	}
}

func appendEnumValue(b []byte, n protoreflect.EnumNumber, ed protoreflect.EnumDescriptor) []byte {
	if ed.FullName() == "google.protobuf.NullValue" {
		return append(b, "null"...)
	}
	if ev := ed.Values().ByNumber(n); ev != nil {
		b = append(b, '"')
		b = append(b, ev.Name()...)
		return append(b, '"')
	}
	return strconv.AppendInt(b, int64(n), 10)
}
