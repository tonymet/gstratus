package spec

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
)

var errTruncated = errors.New("truncated binary spec record")

type binEncoder struct {
	buf []byte
}

func (e *binEncoder) writeUvarint(v uint64) {
	e.buf = binary.AppendUvarint(e.buf, v)
}

func (e *binEncoder) writeBool(v bool) {
	if v {
		e.buf = append(e.buf, 1)
	} else {
		e.buf = append(e.buf, 0)
	}
}

func (e *binEncoder) writeString(s string) {
	e.writeUvarint(uint64(len(s)))
	e.buf = append(e.buf, s...)
}

type binDecoder struct {
	data []byte
	pos  int
}

func (d *binDecoder) readUvarint() (uint64, error) {
	v, n := binary.Uvarint(d.data[d.pos:])
	if n <= 0 {
		return 0, errTruncated
	}
	d.pos += n
	return v, nil
}

func (d *binDecoder) readBool() (bool, error) {
	if d.pos >= len(d.data) {
		return false, errTruncated
	}
	b := d.data[d.pos]
	d.pos++
	return b != 0, nil
}

func (d *binDecoder) readString() (string, error) {
	n, err := d.readUvarint()
	if err != nil {
		return "", err
	}
	if n > uint64(len(d.data)-d.pos) {
		return "", errTruncated
	}
	s := string(d.data[d.pos : d.pos+int(n)])
	d.pos += int(n)
	return s, nil
}

// EncodeCLISpec encodes a CLISpec using machine-independent uvarint + length-prefixed UTF-8 strings.
func EncodeCLISpec(c CLISpec) []byte {
	var e binEncoder
	e.writeString(c.Command)
	e.writeString(c.Summary)
	e.writeString(c.Usage)
	e.writeString(c.APIMethodID)
	e.writeString(c.ResponseKey)

	e.writeUvarint(uint64(len(c.Columns)))
	for _, col := range c.Columns {
		e.writeString(col.Header)
		e.writeString(col.Field)
		e.writeString(col.Transform)
	}

	e.writeUvarint(uint64(len(c.Args)))
	for _, a := range c.Args {
		e.writeString(a.Name)
		e.writeString(a.Description)
		e.writeBool(a.Required)
	}

	e.writeUvarint(uint64(len(c.Flags)))
	for _, f := range c.Flags {
		e.writeString(f.Name)
		e.writeString(f.Alias)
		e.writeString(f.Type)
		e.writeString(f.Default)
		e.writeString(f.Description)
		e.writeBool(f.Negatable)
		e.writeBool(f.Required)
	}
	return e.buf
}

// DecodeCLISpec decodes a CLISpec from r.
func DecodeCLISpec(r io.Reader) (*CLISpec, error) {
	data, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil {
		return nil, err
	}
	d := binDecoder{data: data}
	var out CLISpec
	if out.Command, err = d.readString(); err != nil {
		return nil, err
	}
	if out.Summary, err = d.readString(); err != nil {
		return nil, err
	}
	if out.Usage, err = d.readString(); err != nil {
		return nil, err
	}
	if out.APIMethodID, err = d.readString(); err != nil {
		return nil, err
	}
	if out.ResponseKey, err = d.readString(); err != nil {
		return nil, err
	}

	colCount, err := d.readUvarint()
	if err != nil {
		return nil, err
	}
	if colCount > 256 {
		return nil, fmt.Errorf("corrupt col count %d", colCount)
	}
	out.Columns = make([]ColumnSpec, colCount)
	for i := range out.Columns {
		if out.Columns[i].Header, err = d.readString(); err != nil {
			return nil, err
		}
		if out.Columns[i].Field, err = d.readString(); err != nil {
			return nil, err
		}
		if out.Columns[i].Transform, err = d.readString(); err != nil {
			return nil, err
		}
	}

	argCount, err := d.readUvarint()
	if err != nil {
		return nil, err
	}
	if argCount > 1024 {
		return nil, fmt.Errorf("corrupt arg count %d", argCount)
	}
	out.Args = make([]ArgSpec, argCount)
	for i := range out.Args {
		if out.Args[i].Name, err = d.readString(); err != nil {
			return nil, err
		}
		if out.Args[i].Description, err = d.readString(); err != nil {
			return nil, err
		}
		if out.Args[i].Required, err = d.readBool(); err != nil {
			return nil, err
		}
	}

	flagCount, err := d.readUvarint()
	if err != nil {
		return nil, err
	}
	if flagCount > 4096 {
		return nil, fmt.Errorf("corrupt flag count %d", flagCount)
	}
	out.Flags = make([]FlagSpec, flagCount)
	for i := range out.Flags {
		if out.Flags[i].Name, err = d.readString(); err != nil {
			return nil, err
		}
		if out.Flags[i].Alias, err = d.readString(); err != nil {
			return nil, err
		}
		if out.Flags[i].Type, err = d.readString(); err != nil {
			return nil, err
		}
		if out.Flags[i].Default, err = d.readString(); err != nil {
			return nil, err
		}
		if out.Flags[i].Description, err = d.readString(); err != nil {
			return nil, err
		}
		if out.Flags[i].Negatable, err = d.readBool(); err != nil {
			return nil, err
		}
		if out.Flags[i].Required, err = d.readBool(); err != nil {
			return nil, err
		}
	}
	return &out, nil
}

// EncodeAPISpec encodes an APISpec deterministically using machine-independent uvarints.
func EncodeAPISpec(a APISpec) []byte {
	var e binEncoder
	e.writeString(a.ID)
	e.writeString(a.Service)
	e.writeString(a.Version)
	e.writeString(a.BaseURL)
	e.writeString(a.HTTPMethod)
	e.writeString(a.Path)

	keys := make([]string, 0, len(a.Parameters))
	for k := range a.Parameters {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	e.writeUvarint(uint64(len(keys)))
	for _, k := range keys {
		p := a.Parameters[k]
		e.writeString(k)
		e.writeString(p.Name)
		e.writeString(p.Location)
		e.writeString(p.Type)
		e.writeBool(p.Required)
	}

	e.writeUvarint(uint64(len(a.Scopes)))
	for _, s := range a.Scopes {
		e.writeString(s)
	}
	return e.buf
}

// DecodeAPISpec decodes an APISpec from r.
func DecodeAPISpec(r io.Reader) (*APISpec, error) {
	data, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil {
		return nil, err
	}
	d := binDecoder{data: data}
	var out APISpec
	if out.ID, err = d.readString(); err != nil {
		return nil, err
	}
	if out.Service, err = d.readString(); err != nil {
		return nil, err
	}
	if out.Version, err = d.readString(); err != nil {
		return nil, err
	}
	if out.BaseURL, err = d.readString(); err != nil {
		return nil, err
	}
	if out.HTTPMethod, err = d.readString(); err != nil {
		return nil, err
	}
	if out.Path, err = d.readString(); err != nil {
		return nil, err
	}

	paramCount, err := d.readUvarint()
	if err != nil {
		return nil, err
	}
	if paramCount > 4096 {
		return nil, fmt.Errorf("corrupt param count %d", paramCount)
	}
	out.Parameters = make(map[string]ParamSpec, paramCount)
	for i := uint64(0); i < paramCount; i++ {
		k, err := d.readString()
		if err != nil {
			return nil, err
		}
		var p ParamSpec
		if p.Name, err = d.readString(); err != nil {
			return nil, err
		}
		if p.Location, err = d.readString(); err != nil {
			return nil, err
		}
		if p.Type, err = d.readString(); err != nil {
			return nil, err
		}
		if p.Required, err = d.readBool(); err != nil {
			return nil, err
		}
		out.Parameters[k] = p
	}

	scopeCount, err := d.readUvarint()
	if err != nil {
		return nil, err
	}
	if scopeCount > 1024 {
		return nil, fmt.Errorf("corrupt scope count %d", scopeCount)
	}
	out.Scopes = make([]string, scopeCount)
	for i := range out.Scopes {
		if out.Scopes[i], err = d.readString(); err != nil {
			return nil, err
		}
	}
	return &out, nil
}
