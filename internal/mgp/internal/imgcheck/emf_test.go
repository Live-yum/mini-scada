package imgcheck

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestSingleBitmapEMFPlus(t *testing.T) {
	le := binary.LittleEndian
	record := func(kind uint32, n int) []byte {
		b := make([]byte, n)
		le.PutUint32(b, kind)
		le.PutUint32(b[4:], uint32(n))
		return b
	}
	for _, compressed := range []bool{false, true} {
		header := record(1, 88)
		copy(header[40:], " EMF")
		bitmap := record(0x05014008, 48)
		le.PutUint32(bitmap[8:], 36)
		le.PutUint32(bitmap[16:], 1)
		le.PutUint32(bitmap[36:], 1)
		copy(bitmap[40:], "\x89PNG\r\n\x1a\n")
		draw := record(0x0001401b, 64)
		if compressed {
			draw = record(0x4001401b, 52)
		}
		le.PutUint32(draw[8:], uint32(len(draw)-12))
		le.PutUint32(draw[36:], 3)
		comment := record(70, 16+len(bitmap)+len(draw)+12)
		le.PutUint32(comment[8:], uint32(len(comment)-12))
		copy(comment[12:], "EMF+")
		copy(comment[16:], bytes.Join([][]byte{bitmap, draw, record(0x4002, 12)}, nil))
		doc := bytes.Join([][]byte{header, comment, record(14, 20)}, nil)
		le.PutUint32(doc[48:], uint32(len(doc)))
		le.PutUint32(doc[52:], 3)
		if !bytes.Equal(EmbeddedPNG(doc), bitmap[40:]) {
			t.Fatal("bitmap not extracted")
		}
		if _, err := ReadHeader(EmbeddedPNG(doc)); err == nil {
			t.Fatal("invalid PNG accepted")
		}
		for i := 0; i < len(doc); i++ {
			if EmbeddedPNG(doc[:i]) != nil {
				t.Fatal("truncated record accepted")
			}
		}
		for _, offset := range []int{88 + 4, 104 + 4, 104 + 8, 104 + len(bitmap) + 2, 104 + len(bitmap) + 36} {
			bad := bytes.Clone(doc)
			bad[offset] ^= 0xff
			if EmbeddedPNG(bad) != nil {
				t.Fatalf("invalid record accepted at %d", offset)
			}
		}
	}
}
