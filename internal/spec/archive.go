package spec

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
)

const (
	archiveMagic = "GSTRAT02"
	headerSize   = 16
	maxKeyLen    = 4096
)

var ErrNotFound = errors.New("spec record not found")

// Entry describes an indexed record inside a spec archive.
type Entry struct {
	Key    string
	Offset uint64
	Length uint32
}

// Archive provides random-access lookups into a packed seekable spec bundle
// using io.ReaderAt, io.SectionReader, and sort.Search.
type Archive struct {
	r       io.ReaderAt
	entries []Entry
}

// WriteArchive packs named byte records into a single seekable archive with a
// fixed 16-byte header, lexicographically sorted index table, and contiguous payloads.
func WriteArchive(w io.Writer, records map[string][]byte) error {
	keys := make([]string, 0, len(records))
	for k := range records {
		if len(k) == 0 || len(k) > maxKeyLen {
			return fmt.Errorf("invalid spec key length for %q", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// Calculate total index size so payload offsets can be computed upfront.
	indexSize := uint64(0)
	for _, k := range keys {
		// 2B keyLen + key + 8B offset + 4B length
		indexSize += uint64(2 + len(k) + 8 + 4)
	}

	var hdr [headerSize]byte
	copy(hdr[0:8], archiveMagic)
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(keys)))
	binary.LittleEndian.PutUint32(hdr[12:16], 0) // reserved flags
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}

	curOffset := uint64(headerSize) + indexSize
	for _, k := range keys {
		payload := records[k]
		var entryBuf [2]byte
		binary.LittleEndian.PutUint16(entryBuf[:], uint16(len(k)))
		if _, err := w.Write(entryBuf[:]); err != nil {
			return err
		}
		if _, err := io.WriteString(w, k); err != nil {
			return err
		}
		var meta [12]byte
		binary.LittleEndian.PutUint64(meta[0:8], curOffset)
		binary.LittleEndian.PutUint32(meta[8:12], uint32(len(payload)))
		if _, err := w.Write(meta[:]); err != nil {
			return err
		}
		curOffset += uint64(len(payload))
	}

	for _, k := range keys {
		if _, err := w.Write(records[k]); err != nil {
			return err
		}
	}
	return nil
}

// OpenArchive reads the fixed header and sorted index table from r using ReadAt.
func OpenArchive(r io.ReaderAt) (*Archive, error) {
	var hdr [headerSize]byte
	if _, err := r.ReadAt(hdr[:], 0); err != nil {
		return nil, fmt.Errorf("read spec header: %w", err)
	}
	if string(hdr[0:8]) != archiveMagic {
		return nil, fmt.Errorf("invalid spec archive magic %q", string(hdr[0:8]))
	}
	count := binary.LittleEndian.Uint32(hdr[8:12])
	entries := make([]Entry, count)

	pos := int64(headerSize)
	var lenBuf [2]byte
	var metaBuf [12]byte
	for i := uint32(0); i < count; i++ {
		if _, err := r.ReadAt(lenBuf[:], pos); err != nil {
			return nil, fmt.Errorf("read index key length: %w", err)
		}
		pos += 2
		kLen := int64(binary.LittleEndian.Uint16(lenBuf[:]))
		if kLen == 0 || kLen > maxKeyLen {
			return nil, fmt.Errorf("corrupt index key length %d", kLen)
		}
		kBytes := make([]byte, kLen)
		if _, err := r.ReadAt(kBytes, pos); err != nil {
			return nil, fmt.Errorf("read index key: %w", err)
		}
		pos += kLen
		if _, err := r.ReadAt(metaBuf[:], pos); err != nil {
			return nil, fmt.Errorf("read index metadata: %w", err)
		}
		pos += 12
		entries[i] = Entry{
			Key:    string(kBytes),
			Offset: binary.LittleEndian.Uint64(metaBuf[0:8]),
			Length: binary.LittleEndian.Uint32(metaBuf[8:12]),
		}
	}
	return &Archive{r: r, entries: entries}, nil
}

// Section returns an io.SectionReader for key using binary search (sort.Search).
func (a *Archive) Section(key string) (*io.SectionReader, error) {
	idx := sort.Search(len(a.entries), func(i int) bool {
		return a.entries[i].Key >= key
	})
	if idx >= len(a.entries) || a.entries[idx].Key != key {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	e := a.entries[idx]
	return io.NewSectionReader(a.r, int64(e.Offset), int64(e.Length)), nil
}

// GetCLI decodes a *.cli.bin entry from the archive.
func (a *Archive) GetCLI(command string) (*CLISpec, error) {
	sr, err := a.Section(command + ".cli.bin")
	if err != nil {
		return nil, err
	}
	return DecodeCLISpec(sr)
}

// GetAPI decodes a *.api.bin entry from the archive.
func (a *Archive) GetAPI(methodID string) (*APISpec, error) {
	sr, err := a.Section(methodID + ".api.bin")
	if err != nil {
		return nil, err
	}
	return DecodeAPISpec(sr)
}

// Entries returns a copy of all indexed entries in sorted order.
func (a *Archive) Entries() []Entry {
	out := make([]Entry, len(a.entries))
	copy(out, a.entries)
	return out
}

// Keys returns all indexed keys in sorted order.
func (a *Archive) Keys() []string {
	out := make([]string, len(a.entries))
	for i, e := range a.entries {
		out[i] = e.Key
	}
	return out
}
