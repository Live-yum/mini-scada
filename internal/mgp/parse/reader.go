package parse

import (
	"fmt"
	"math"
)

// UnsupportedObject 表示遇到尚未验证或越界的 MGP 结构。
type UnsupportedObject struct {
	Message string
}

func (e *UnsupportedObject) Error() string { return e.Message }

func unsupported(format string, args ...any) error {
	return &UnsupportedObject{Message: fmt.Sprintf(format, args...)}
}

// Reader 对应参考实现 object_cursor._Reader：只读、带边界检查的小端读取器。
type Reader struct {
	Data []byte
	Pos  int
	End  int
}

func NewReader(data []byte, offset, end int) (*Reader, error) {
	if offset < 0 || offset > end || end > len(data) {
		return nil, unsupported("对象范围无效")
	}
	return &Reader{Data: data, Pos: offset, End: end}, nil
}

func (r *Reader) Take(size int) ([]byte, error) {
	if size < 0 || size > r.End-r.Pos {
		return nil, unsupported("偏移 %d：对象数据越界", r.Pos)
	}
	value := r.Data[r.Pos : r.Pos+size]
	r.Pos += size
	return value, nil
}

func (r *Reader) U32() (uint32, error) {
	raw, err := r.Take(4)
	if err != nil {
		return 0, err
	}
	return uint32(raw[0]) | uint32(raw[1])<<8 | uint32(raw[2])<<16 | uint32(raw[3])<<24, nil
}

func (r *Reader) I32() (int32, error) {
	value, err := r.U32()
	return int32(value), err
}

func (r *Reader) F32() (float32, error) {
	value, err := r.U32()
	return math.Float32frombits(value), err
}

func (r *Reader) String() ([]byte, error) {
	size, err := r.U32()
	if err != nil {
		return nil, err
	}
	if size > 1_000_000 {
		return nil, unsupported("偏移 %d：字符串长度异常", r.Pos-4)
	}
	return r.Take(int(size))
}

func (r *Reader) EmptyCount(label string) error {
	offset := r.Pos
	count, err := r.U32()
	if err != nil {
		return err
	}
	if count != 0 {
		return unsupported("偏移 %d：%s 有 %d 项，尚未支持", offset, label, count)
	}
	return nil
}

func (r *Reader) Count(label string) (int, error) {
	offset := r.Pos
	count, err := r.U32()
	if err != nil {
		return 0, err
	}
	if count > 10000 {
		return 0, unsupported("偏移 %d：%s 数量异常", offset, label)
	}
	return int(count), nil
}
