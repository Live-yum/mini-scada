package parse

// 本文件移植 converter/src/mgp_parse/tail_cursor.py：在边界内检查对象之后的
// 页面数据（VBA 脚本、嵌入 OLE 与可选背景图标志），不执行/不解释内嵌字节。
// 参考实现返回完整 dict；Go 侧 analyze 只消费背景标志与偏移，故 Tail 只保留
// 这两个字段，读取顺序与 Python 完全一致。

// Tail 对应参考实现 tail_cursor.inspect_tail 的返回值。
type Tail struct {
	BackgroundFlag   int
	BackgroundOffset int
}

func inspectTail(data []byte, offset int) (Tail, error) {
	reader, err := NewReader(data, offset, len(data))
	if err != nil {
		return Tail{}, err
	}
	count, err := reader.Count("VBA 文件名")
	if err != nil {
		return Tail{}, err
	}
	for i := 0; i < count; i++ {
		if _, err := reader.String(); err != nil {
			return Tail{}, err
		}
	}
	count, err = reader.Count("VBA 模块")
	if err != nil {
		return Tail{}, err
	}
	for i := 0; i < count; i++ {
		if _, err := reader.String(); err != nil {
			return Tail{}, err
		}
		if _, err := reader.U32(); err != nil {
			return Tail{}, err
		}
		if _, err := reader.U32(); err != nil {
			return Tail{}, err
		}
		codeSize, err := reader.U32()
		if err != nil {
			return Tail{}, err
		}
		if _, err := reader.Take(int(codeSize)); err != nil {
			return Tail{}, err
		}
	}
	count, err = reader.Count("页面类型")
	if err != nil {
		return Tail{}, err
	}
	for i := 0; i < count; i++ {
		if _, err := reader.String(); err != nil {
			return Tail{}, err
		}
	}
	if _, err := reader.I32(); err != nil {
		return Tail{}, err
	}
	if _, err := reader.I32(); err != nil {
		return Tail{}, err
	}
	oleSize, err := reader.U32()
	if err != nil {
		return Tail{}, err
	}
	if _, err := reader.Take(int(oleSize)); err != nil {
		return Tail{}, err
	}
	flagOffset := reader.Pos
	backgroundFlag, err := reader.U32()
	if err != nil {
		return Tail{}, err
	}
	if backgroundFlag != 0 && backgroundFlag != 1 {
		return Tail{}, unsupported("偏移 %d：背景图标志 %d 无效", flagOffset, backgroundFlag)
	}
	return Tail{BackgroundFlag: int(backgroundFlag), BackgroundOffset: reader.Pos}, nil
}
