package sqlite3ro

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenValidation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.db")
	if err := os.WriteFile(p, []byte("not sqlite"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(p); err == nil {
		t.Fatal("expected error for short file")
	}
	badMagic := make([]byte, 4096)
	if err := os.WriteFile(p, badMagic, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(p); err == nil {
		t.Fatal("expected error for bad magic")
	}
}

func TestScanInteriorOverflowAndIndexBTree(t *testing.T) {
	const pageSize = 512
	// Build a 6-page SQLite3 database:
	// Page 1: sqlite_schema with 2 tables:
	//   - credentials -> rootpage 2 (interior 0x05 pointing to leaf 3 and leaf 4)
	//   - tokens      -> rootpage 6 (WITHOUT ROWID index leaf 0x0a)
	// Page 5: overflow page for a large (>512 byte) row in leaf 3.
	buf := make([]byte, 6*pageSize)
	copy(buf[0:16], "SQLite format 3\x00")
	binary.BigEndian.PutUint16(buf[16:18], pageSize)
	buf[18], buf[19] = 1, 1
	buf[21], buf[22], buf[23] = 64, 32, 32
	binary.BigEndian.PutUint32(buf[28:32], 6)

	// Page 1: sqlite_schema.
	s1 := encodeRec(recText("table"), recText("credentials"), recText("credentials"), recInt8(2), recText("CREATE TABLE credentials(a TEXT, v TEXT)"))
	s2 := encodeRec(recText("table"), recText("tokens"), recText("tokens"), recInt8(6), recText("CREATE TABLE tokens(a TEXT PRIMARY KEY, t TEXT) WITHOUT ROWID"))
	writePageCells(buf[0:pageSize], 100, 0x0d, 0, [][]byte{
		leafTableCell(1, s1),
		leafTableCell(2, s2),
	})

	// Page 2: interior table (0x05) -> left child page 3 (rowid 1), right-most child page 4.
	ic := make([]byte, 0, 8)
	ic = binary.BigEndian.AppendUint32(ic, 3)
	ic = appendVarint(ic, 1)
	writePageCells(buf[1*pageSize:2*pageSize], 0, 0x05, 4, [][]byte{ic})

	// Page 3: leaf table (0x0d) with an overflow payload (> 512 - 35 = 477 bytes) spilling to page 5.
	largeVal := strings.Repeat("Z", 600)
	r1 := encodeRec(recText("user-1@example.com"), recText(largeVal))
	P := len(r1)
	localLen := 39 + ((P - 39) % (pageSize - 4))
	if localLen > pageSize-35 {
		localLen = 39
	}
	var c1 []byte
	c1 = appendVarint(c1, uint64(P))
	c1 = appendVarint(c1, 1)
	c1 = append(c1, r1[:localLen]...)
	c1 = binary.BigEndian.AppendUint32(c1, 5) // overflow page 5
	writePageCells(buf[2*pageSize:3*pageSize], 0, 0x0d, 0, [][]byte{c1})

	// Page 5: overflow page (next=0, remaining bytes).
	ovf := buf[4*pageSize : 5*pageSize]
	binary.BigEndian.PutUint32(ovf[0:4], 0)
	copy(ovf[4:], r1[localLen:])

	// Page 4: leaf table (0x0d) second row.
	r2 := encodeRec(recText("user-2@example.com"), recText("small"))
	writePageCells(buf[3*pageSize:4*pageSize], 0, 0x0d, 0, [][]byte{leafTableCell(2, r2)})

	// Page 6: WITHOUT ROWID index leaf (0x0a).
	idxRec := encodeRec(recText("alice@example.com"), recText("ya29.tok"))
	var idxCell []byte
	idxCell = appendVarint(idxCell, uint64(len(idxRec)))
	idxCell = append(idxCell, idxRec...)
	writePageCells(buf[5*pageSize:6*pageSize], 0, 0x0a, 0, [][]byte{idxCell})

	dbPath := filepath.Join(t.TempDir(), "complex.db")
	if err := os.WriteFile(dbPath, buf, 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	rows, err := db.ScanTable("credentials")
	if err != nil {
		t.Fatalf("ScanTable(credentials): %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0][0].String() != "user-1@example.com" || rows[0][1].String() != largeVal {
		t.Fatalf("overflow row mismatch: got len=%d", len(rows[0][1].String()))
	}
	if rows[1][0].String() != "user-2@example.com" || rows[1][1].String() != "small" {
		t.Fatalf("second row mismatch: %+v", rows[1])
	}

	tokRows, err := db.ScanTable("tokens")
	if err != nil {
		t.Fatalf("ScanTable(tokens): %v", err)
	}
	if len(tokRows) != 1 || tokRows[0][0].String() != "alice@example.com" || tokRows[0][1].String() != "ya29.tok" {
		t.Fatalf("WITHOUT ROWID row mismatch: %+v", tokRows)
	}
}

func writePageCells(page []byte, hdrOff int, pageType byte, rightChild uint32, cells [][]byte) {
	page[hdrOff] = pageType
	binary.BigEndian.PutUint16(page[hdrOff+3:hdrOff+5], uint16(len(cells)))
	ptrOff := hdrOff + 8
	if pageType == 0x05 || pageType == 0x02 {
		binary.BigEndian.PutUint32(page[hdrOff+8:hdrOff+12], rightChild)
		ptrOff = hdrOff + 12
	}
	pos := len(page)
	for i, c := range cells {
		pos -= len(c)
		copy(page[pos:pos+len(c)], c)
		binary.BigEndian.PutUint16(page[ptrOff+i*2:ptrOff+i*2+2], uint16(pos))
	}
	binary.BigEndian.PutUint16(page[hdrOff+5:hdrOff+7], uint16(pos))
}

func leafTableCell(rowid uint64, payload []byte) []byte {
	var out []byte
	out = appendVarint(out, uint64(len(payload)))
	out = appendVarint(out, rowid)
	return append(out, payload...)
}

type recCol struct {
	st   uint64
	data []byte
}

func recText(s string) recCol {
	b := []byte(s)
	return recCol{st: uint64(len(b)*2 + 13), data: b}
}

func recInt8(v byte) recCol {
	return recCol{st: 1, data: []byte{v}}
}

func encodeRec(cols ...recCol) []byte {
	var hdr, body []byte
	for _, c := range cols {
		hdr = appendVarint(hdr, c.st)
		body = append(body, c.data...)
	}
	hdrLen := len(hdr) + 1
	if hdrLen >= 128 {
		hdrLen++
	}
	var out []byte
	out = appendVarint(out, uint64(hdrLen))
	out = append(out, hdr...)
	return append(out, body...)
}

func appendVarint(dst []byte, v uint64) []byte {
	var tmp [9]byte
	n := 0
	for {
		tmp[n] = byte(v & 0x7f)
		v >>= 7
		n++
		if v == 0 {
			break
		}
	}
	for i := n - 1; i >= 0; i-- {
		b := tmp[i]
		if i > 0 {
			b |= 0x80
		}
		dst = append(dst, b)
	}
	return dst
}
