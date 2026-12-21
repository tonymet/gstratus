// Package sqlite3ro implements a minimal, zero-dependency, read-only SQLite3
// database file reader in pure Go. It supports scanning tables (including
// overflow pages and WITHOUT ROWID index B-trees) without CGO.
package sqlite3ro

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
)

var sqliteMagic = []byte("SQLite format 3\x00")

// ValueKind identifies the decoded SQLite record value type.
type ValueKind uint8

const (
	KindNull ValueKind = iota
	KindInt
	KindFloat
	KindText
	KindBlob
)

// Value represents a single decoded column value from a SQLite record.
type Value struct {
	Kind  ValueKind
	Int   int64
	Float float64
	Bytes []byte
}

// String returns a string representation of the value for TEXT/BLOB/INT/FLOAT/NULL.
func (v Value) String() string {
	switch v.Kind {
	case KindText, KindBlob:
		return string(v.Bytes)
	case KindInt:
		return fmt.Sprintf("%d", v.Int)
	case KindFloat:
		return fmt.Sprintf("%g", v.Float)
	default:
		return ""
	}
}

// TableMeta holds metadata about a table discovered in sqlite_schema.
type TableMeta struct {
	Name     string
	RootPage uint32
	SQL      string
}

// DB provides read-only access to a SQLite3 database file.
type DB struct {
	f          *os.File
	pageSize   uint32
	usableSize uint32
	numPages   uint32
}

// Open opens a SQLite3 database file in read-only mode and validates its header.
func Open(path string) (*DB, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if info.Size() < 100 {
		_ = f.Close()
		return nil, errors.New("sqlite3ro: file smaller than 100-byte header")
	}

	var hdr [100]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("sqlite3ro: read header: %w", err)
	}
	if !bytes.Equal(hdr[:16], sqliteMagic) {
		_ = f.Close()
		return nil, errors.New("sqlite3ro: invalid SQLite magic header")
	}

	rawPageSize := binary.BigEndian.Uint16(hdr[16:18])
	var pageSize uint32
	if rawPageSize == 1 {
		pageSize = 65536
	} else {
		pageSize = uint32(rawPageSize)
	}
	if pageSize < 512 || pageSize > 65536 || (pageSize&(pageSize-1)) != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("sqlite3ro: invalid page size %d", pageSize)
	}

	reserved := uint32(hdr[20])
	if reserved >= pageSize-35 {
		_ = f.Close()
		return nil, fmt.Errorf("sqlite3ro: invalid reserved space %d", reserved)
	}
	usableSize := pageSize - reserved
	numPages := uint32(info.Size() / int64(pageSize))
	if numPages == 0 {
		numPages = 1
	}

	return &DB{
		f:          f,
		pageSize:   pageSize,
		usableSize: usableSize,
		numPages:   numPages,
	}, nil
}

// Close closes the underlying file handle.
func (db *DB) Close() error {
	if db.f == nil {
		return nil
	}
	err := db.f.Close()
	db.f = nil
	return err
}

// Tables returns all user tables defined in sqlite_schema.
func (db *DB) Tables() ([]TableMeta, error) {
	rows, err := db.scanBTree(1)
	if err != nil {
		return nil, fmt.Errorf("sqlite3ro: scan sqlite_schema: %w", err)
	}
	var out []TableMeta
	for _, row := range rows {
		if len(row) < 5 {
			continue
		}
		if row[0].String() != "table" {
			continue
		}
		out = append(out, TableMeta{
			Name:     row[1].String(),
			RootPage: uint32(row[3].Int),
			SQL:      row[4].String(),
		})
	}
	return out, nil
}

// ScanTable reads all rows from the named table as slices of decoded column Values.
func (db *DB) ScanTable(name string) ([][]Value, error) {
	tables, err := db.Tables()
	if err != nil {
		return nil, err
	}
	for _, t := range tables {
		if strings.EqualFold(t.Name, name) {
			if t.RootPage == 0 {
				return nil, fmt.Errorf("sqlite3ro: table %q has invalid rootpage 0", name)
			}
			return db.scanBTree(t.RootPage)
		}
	}
	return nil, fmt.Errorf("sqlite3ro: table %q not found", name)
}

func (db *DB) readPage(pageNum uint32) ([]byte, error) {
	if pageNum == 0 || pageNum > db.numPages {
		return nil, fmt.Errorf("sqlite3ro: page %d out of range [1..%d]", pageNum, db.numPages)
	}
	buf := make([]byte, db.pageSize)
	off := int64(pageNum-1) * int64(db.pageSize)
	n, err := db.f.ReadAt(buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if n < 12 {
		return nil, fmt.Errorf("sqlite3ro: short read on page %d (%d bytes)", pageNum, n)
	}
	return buf[:n], nil
}

func (db *DB) scanBTree(rootPage uint32) ([][]Value, error) {
	var rows [][]Value
	visited := make(map[uint32]bool)

	var walk func(pageNum uint32) error
	walk = func(pageNum uint32) error {
		if visited[pageNum] {
			return fmt.Errorf("sqlite3ro: cycle detected at page %d", pageNum)
		}
		visited[pageNum] = true

		page, err := db.readPage(pageNum)
		if err != nil {
			return err
		}
		hdrOff := 0
		if pageNum == 1 {
			hdrOff = 100
		}
		if hdrOff+8 > len(page) {
			return fmt.Errorf("sqlite3ro: truncated btree header on page %d", pageNum)
		}

		pageType := page[hdrOff]
		cellCount := int(binary.BigEndian.Uint16(page[hdrOff+3 : hdrOff+5]))

		var cellPtrOff int
		var rightMostChild uint32
		isInterior := false

		switch pageType {
		case 0x05, 0x02: // interior table (0x05) or interior index (0x02)
			if hdrOff+12 > len(page) {
				return fmt.Errorf("sqlite3ro: truncated interior header on page %d", pageNum)
			}
			rightMostChild = binary.BigEndian.Uint32(page[hdrOff+8 : hdrOff+12])
			cellPtrOff = hdrOff + 12
			isInterior = true
		case 0x0d, 0x0a: // leaf table (0x0d) or leaf index (0x0a)
			cellPtrOff = hdrOff + 8
		default:
			return fmt.Errorf("sqlite3ro: unsupported btree page type 0x%02x on page %d", pageType, pageNum)
		}

		if cellPtrOff+cellCount*2 > len(page) {
			return fmt.Errorf("sqlite3ro: cell pointer array out of bounds on page %d", pageNum)
		}

		for i := 0; i < cellCount; i++ {
			cellOff := int(binary.BigEndian.Uint16(page[cellPtrOff+i*2 : cellPtrOff+i*2+2]))
			if cellOff >= len(page) {
				return fmt.Errorf("sqlite3ro: cell offset %d out of bounds on page %d", cellOff, pageNum)
			}

			switch pageType {
			case 0x05: // interior table: 4-byte left child + varint rowid
				if cellOff+4 > len(page) {
					return fmt.Errorf("sqlite3ro: truncated interior cell on page %d", pageNum)
				}
				leftChild := binary.BigEndian.Uint32(page[cellOff : cellOff+4])
				if err := walk(leftChild); err != nil {
					return err
				}
			case 0x02: // interior index: 4-byte left child + payload
				if cellOff+4 > len(page) {
					return fmt.Errorf("sqlite3ro: truncated index interior cell on page %d", pageNum)
				}
				leftChild := binary.BigEndian.Uint32(page[cellOff : cellOff+4])
				if err := walk(leftChild); err != nil {
					return err
				}
				payload, err := db.readCellPayload(page, cellOff+4, false)
				if err != nil {
					return err
				}
				rec, err := decodeRecord(payload)
				if err != nil {
					return err
				}
				rows = append(rows, rec)
			case 0x0d: // leaf table: varint payloadSize + varint rowid + payload
				payload, err := db.readCellPayload(page, cellOff, true)
				if err != nil {
					return err
				}
				rec, err := decodeRecord(payload)
				if err != nil {
					return err
				}
				rows = append(rows, rec)
			case 0x0a: // leaf index: varint payloadSize + payload
				payload, err := db.readCellPayload(page, cellOff, false)
				if err != nil {
					return err
				}
				rec, err := decodeRecord(payload)
				if err != nil {
					return err
				}
				rows = append(rows, rec)
			}
		}

		if isInterior && rightMostChild != 0 {
			if err := walk(rightMostChild); err != nil {
				return err
			}
		}
		return nil
	}

	if err := walk(rootPage); err != nil {
		return nil, err
	}
	return rows, nil
}

func (db *DB) readCellPayload(page []byte, off int, hasRowID bool) ([]byte, error) {
	payloadLenU, n := readVarint(page[off:])
	if n == 0 {
		return nil, errors.New("sqlite3ro: invalid payload length varint")
	}
	off += n
	if hasRowID {
		_, rn := readVarint(page[off:])
		if rn == 0 {
			return nil, errors.New("sqlite3ro: invalid rowid varint")
		}
		off += rn
	}

	P := int(payloadLenU)
	if P < 0 || P > 64*1024*1024 {
		return nil, fmt.Errorf("sqlite3ro: unreasonable payload size %d", P)
	}
	U := int(db.usableSize)
	var X int
	if hasRowID {
		X = U - 35
	} else {
		X = ((U - 12) * 64 / 255) - 23
	}

	localLen := P
	hasOverflow := false
	if P > X {
		M := ((U - 12) * 32 / 255) - 23
		K := M + ((P - M) % (U - 4))
		if K <= X {
			localLen = K
		} else {
			localLen = M
		}
		hasOverflow = true
	}

	if off+localLen > len(page) {
		return nil, fmt.Errorf("sqlite3ro: local payload out of bounds (%d+%d > %d)", off, localLen, len(page))
	}

	out := make([]byte, P)
	copy(out[:localLen], page[off:off+localLen])
	if !hasOverflow {
		return out, nil
	}

	if off+localLen+4 > len(page) {
		return nil, errors.New("sqlite3ro: missing overflow page pointer")
	}
	ovfPage := binary.BigEndian.Uint32(page[off+localLen : off+localLen+4])
	pos := localLen
	seen := make(map[uint32]bool)
	for pos < P {
		if ovfPage == 0 {
			return nil, errors.New("sqlite3ro: premature end of overflow chain")
		}
		if seen[ovfPage] {
			return nil, fmt.Errorf("sqlite3ro: overflow cycle at page %d", ovfPage)
		}
		seen[ovfPage] = true

		pg, err := db.readPage(ovfPage)
		if err != nil {
			return nil, err
		}
		next := binary.BigEndian.Uint32(pg[:4])
		chunkMax := U - 4
		if chunkMax > len(pg)-4 {
			chunkMax = len(pg) - 4
		}
		need := P - pos
		if need > chunkMax {
			need = chunkMax
		}
		copy(out[pos:pos+need], pg[4:4+need])
		pos += need
		ovfPage = next
	}
	return out, nil
}

func decodeRecord(payload []byte) ([]Value, error) {
	if len(payload) == 0 {
		return nil, nil
	}
	hdrSizeU, n := readVarint(payload)
	if n == 0 || int(hdrSizeU) > len(payload) {
		return nil, errors.New("sqlite3ro: invalid record header size")
	}
	hdrSize := int(hdrSizeU)

	var serialTypes []uint64
	hPos := n
	for hPos < hdrSize {
		st, sn := readVarint(payload[hPos:hdrSize])
		if sn == 0 {
			return nil, errors.New("sqlite3ro: invalid serial type varint")
		}
		serialTypes = append(serialTypes, st)
		hPos += sn
	}

	vals := make([]Value, len(serialTypes))
	dPos := hdrSize
	for i, st := range serialTypes {
		switch {
		case st == 0:
			vals[i] = Value{Kind: KindNull}
		case st == 1:
			if dPos+1 > len(payload) {
				return nil, errors.New("sqlite3ro: truncated int8")
			}
			vals[i] = Value{Kind: KindInt, Int: int64(int8(payload[dPos]))}
			dPos++
		case st == 2:
			if dPos+2 > len(payload) {
				return nil, errors.New("sqlite3ro: truncated int16")
			}
			vals[i] = Value{Kind: KindInt, Int: int64(int16(binary.BigEndian.Uint16(payload[dPos : dPos+2])))}
			dPos += 2
		case st == 3:
			if dPos+3 > len(payload) {
				return nil, errors.New("sqlite3ro: truncated int24")
			}
			v := int32(payload[dPos])<<16 | int32(payload[dPos+1])<<8 | int32(payload[dPos+2])
			if v&0x800000 != 0 {
				v |= ^0xffffff
			}
			vals[i] = Value{Kind: KindInt, Int: int64(v)}
			dPos += 3
		case st == 4:
			if dPos+4 > len(payload) {
				return nil, errors.New("sqlite3ro: truncated int32")
			}
			vals[i] = Value{Kind: KindInt, Int: int64(int32(binary.BigEndian.Uint32(payload[dPos : dPos+4])))}
			dPos += 4
		case st == 5:
			if dPos+6 > len(payload) {
				return nil, errors.New("sqlite3ro: truncated int48")
			}
			var v int64
			for b := 0; b < 6; b++ {
				v = (v << 8) | int64(payload[dPos+b])
			}
			if v&(1<<47) != 0 {
				v |= ^((1 << 48) - 1)
			}
			vals[i] = Value{Kind: KindInt, Int: v}
			dPos += 6
		case st == 6:
			if dPos+8 > len(payload) {
				return nil, errors.New("sqlite3ro: truncated int64")
			}
			vals[i] = Value{Kind: KindInt, Int: int64(binary.BigEndian.Uint64(payload[dPos : dPos+8]))}
			dPos += 8
		case st == 7:
			if dPos+8 > len(payload) {
				return nil, errors.New("sqlite3ro: truncated float64")
			}
			bits := binary.BigEndian.Uint64(payload[dPos : dPos+8])
			vals[i] = Value{Kind: KindFloat, Float: math.Float64frombits(bits)}
			dPos += 8
		case st == 8:
			vals[i] = Value{Kind: KindInt, Int: 0}
		case st == 9:
			vals[i] = Value{Kind: KindInt, Int: 1}
		case st == 10 || st == 11:
			vals[i] = Value{Kind: KindNull}
		case st >= 12 && st%2 == 0:
			size := int((st - 12) / 2)
			if dPos+size > len(payload) {
				return nil, errors.New("sqlite3ro: truncated blob")
			}
			b := make([]byte, size)
			copy(b, payload[dPos:dPos+size])
			vals[i] = Value{Kind: KindBlob, Bytes: b}
			dPos += size
		case st >= 13 && st%2 == 1:
			size := int((st - 13) / 2)
			if dPos+size > len(payload) {
				return nil, errors.New("sqlite3ro: truncated text")
			}
			b := make([]byte, size)
			copy(b, payload[dPos:dPos+size])
			vals[i] = Value{Kind: KindText, Bytes: b}
			dPos += size
		}
	}
	return vals, nil
}

// readVarint decodes a SQLite 1-9 byte big-endian varint.
func readVarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < 8 && i < len(b); i++ {
		c := b[i]
		v = (v << 7) | uint64(c&0x7f)
		if c&0x80 == 0 {
			return v, i + 1
		}
	}
	if len(b) >= 9 {
		return (v << 8) | uint64(b[8]), 9
	}
	return 0, 0
}
