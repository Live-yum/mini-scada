package imgcheck

import (
	"bytes"
	"encoding/binary"
)

// EmbeddedPNG recognizes a single compressed bitmap drawn once in a dual EMF+
// stream. Never replay records or invoke a native graphics decoder. The caller
// must still validate the returned PNG with ReadHeader before decoding.
func EmbeddedPNG(data []byte) []byte {
	le := binary.LittleEndian
	if len(data) < 88 || DetectFormat(data) != "EMF" || uint64(le.Uint32(data[48:])) != uint64(len(data)) {
		return nil
	}
	var bitmap []byte
	var id uint16
	var drawn, ended bool
	count := le.Uint32(data[52:])
	if count > 4096 {
		return nil
	}
	for i := uint32(0); i < count; i++ {
		if len(data) < 8 {
			return nil
		}
		kind, n := le.Uint32(data), le.Uint32(data[4:])
		if n < 8 || n%4 != 0 || uint64(n) > uint64(len(data)) {
			return nil
		}
		r := data[:n]
		data = data[n:]
		switch kind {
		case 1:
			if i != 0 || n < 88 {
				return nil
			}
		case 14:
			if i+1 != count || len(data) != 0 || !ended || !drawn {
				return nil
			}
			return bitmap
		case 21, 30, 33, 34, 76, 81, 98: // legacy GDI fallback records
		case 70:
			if n < 16 || le.Uint32(r[8:]) != n-12 || string(r[12:16]) != "EMF+" {
				return nil
			}
			for p := r[16:]; len(p) > 0; {
				if ended || len(p) < 12 {
					return nil
				}
				typ, flags, size := le.Uint16(p), le.Uint16(p[2:]), le.Uint32(p[4:])
				if size < 12 || size%4 != 0 || uint64(size) > uint64(len(p)) || le.Uint32(p[8:]) != size-12 {
					return nil
				}
				body := p[12:size]
				p = p[size:]
				switch typ {
				case 0x4001, 0x401e, 0x4021, 0x402a, 0x4030, 0x4033:
				case 0x4002:
					ended = true
				case 0x4008:
					switch flags >> 8 {
					case 3, 8: // path or image attributes
					case 5:
						if bitmap != nil || len(body) < 36 || le.Uint32(body[4:]) != 1 || le.Uint32(body[24:]) != 1 || !bytes.HasPrefix(body[28:], []byte("\x89PNG\r\n\x1a\n")) {
							return nil
						}
						bitmap = body[28:]
						id = flags & 255
					default:
						return nil
					}
				case 0x401b:
					// DrawImagePoints stores three destinations as floats or compressed int16 pairs.
					validPoints := (flags == id && len(body) == 52) || (flags == (id|0x4000) && len(body) == 40)
					if drawn || bitmap == nil || !validPoints || le.Uint32(body[24:]) != 3 {
						return nil
					}
					drawn = true
				default:
					return nil
				}
			}
		default:
			return nil
		}
	}
	return nil
}
