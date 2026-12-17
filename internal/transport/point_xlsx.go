package transport

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/xuri/excelize/v2"
)

const maxXLSXUncompressed = 64 << 20
const maxXLSXEntry = 16 << 20

// The supported templates use at most 17 columns. Leave room for ordinary
// trailing annotations, formatting and gaps without materializing an
// Excel-wide logical matrix from a small XML member.
const maxPointXLSXColumns = 256
const maxPointXLSXSlots = 1_000_000

// Inspect the complete OOXML package before Excelize reads any cell. We reject
// macros, external relationships and all formula-bearing XML, including sheets
// other than the one selected for import. No workbook code is ever executed.
func validateXLSX(data []byte) error {
	zr, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return errors.New("无效 XLSX 文件")
	}
	if len(zr.File) > 1000 {
		return errors.New("XLSX 文件条目过多")
	}
	seen := map[string]bool{}
	var total uint64
	for _, f := range zr.File {
		name := f.Name
		lower := strings.ToLower(name)
		if name == "" || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || path.Clean(name) != strings.TrimSuffix(name, "/") || strings.HasPrefix(name, "../") || strings.Contains(name, ":") || f.Mode()&os.ModeSymlink != 0 {
			return errors.New("XLSX 路径或条目无效")
		}
		if seen[lower] {
			return errors.New("XLSX 包含重复条目")
		}
		seen[lower] = true
		if f.FileInfo().IsDir() {
			continue
		}
		if f.UncompressedSize64 > maxXLSXEntry {
			return errors.New("XLSX 单个条目过大")
		}
		total += f.UncompressedSize64
		if total > maxXLSXUncompressed || f.UncompressedSize64 > 0 && (f.CompressedSize64 == 0 || f.UncompressedSize64 > f.CompressedSize64*200) {
			return errors.New("XLSX 解压限制超出")
		}
		if !strings.HasSuffix(lower, ".xml") && !strings.HasSuffix(lower, ".rels") {
			return errors.New("XLSX 不允许二进制、宏、外部对象或附件")
		}
		if strings.Contains(lower, "externallinks/") || strings.Contains(lower, "vbaproject") || strings.Contains(lower, "connections.xml") {
			return errors.New("XLSX 不允许外部链接或宏")
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		content, err := io.ReadAll(io.LimitReader(r, maxXLSXEntry+1))
		closeErr := r.Close()
		if err != nil || closeErr != nil || len(content) > maxXLSXEntry || uint64(len(content)) != f.UncompressedSize64 {
			return errors.New("XLSX 条目损坏或超限")
		}
		if err := inspectPointXLSXXML(content, maxPointXLSXColumns, maxPointXLSXSlots); err != nil {
			return err
		}
	}
	return nil
}

// inspectPointXLSXXML runs before the workbook library. Count row width from
// both explicit coordinates and implicitly positioned cells, including gaps.
func inspectPointXLSXXML(content []byte, maxColumns, maxSlots int) error {
	d := xml.NewDecoder(bytes.NewReader(content))
	depth := 0
	worksheet, inRow := false, false
	column, width, remaining := 0, 0, maxSlots
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("XLSX XML 无效")
		}
		if end, ok := tok.(xml.EndElement); ok {
			depth--
			if worksheet && strings.EqualFold(end.Name.Local, "row") {
				inRow = false
				remaining -= width
			}
		}
		if start, ok := tok.(xml.StartElement); ok {
			tag := strings.ToLower(start.Name.Local)
			if depth == 0 {
				worksheet = tag == "worksheet"
			}
			depth++
			if worksheet {
				switch tag {
				case "row":
					if inRow {
						return errors.New("XLSX 工作表行结构无效")
					}
					inRow, column, width = true, 0, 0
				case "c":
					if inRow {
						column++
						for _, attr := range start.Attr {
							if attr.Name.Local == "r" && attr.Value != "" {
								column, _, err = excelize.CellNameToCoordinates(attr.Value)
								if err != nil {
									return errors.New("XLSX 单元格坐标无效")
								}
							}
						}
						width = max(width, column)
						if width > maxColumns || width > remaining {
							return errors.New("XLSX 工作表列宽或单元格总数超限")
						}
					}
				}
			}
			if tag == "f" || tag == "formula" || tag == "formula1" || tag == "formula2" || tag == "definedname" || tag == "oleobject" || tag == "externalreference" {
				return errors.New("XLSX 不允许公式、外部引用或嵌入对象")
			}
			for _, a := range start.Attr {
				v := strings.ToLower(a.Value)
				if (strings.EqualFold(a.Name.Local, "TargetMode") && v == "external") || (strings.EqualFold(a.Name.Local, "Target") && (strings.Contains(v, "://") || strings.HasPrefix(v, "//"))) || strings.Contains(v, "macroenabled") || strings.Contains(v, "vbaproject") || strings.Contains(v, "externallink") || strings.Contains(v, "oleobject") {
					return errors.New("XLSX 不允许宏或外部链接")
				}
			}
		}
	}
}

func pointXLSXAsCSV(data []byte) ([]byte, error) {
	rows, err := pointXLSXRows(data)
	if err != nil {
		return nil, err
	}
	return pointXLSXRowsAsCSV(rows)
}

func pointXLSXRowsAsCSV(rows [][]string) ([]byte, error) {
	var out bytes.Buffer
	w := csv.NewWriter(&out)
	for _, cells := range rows {
		if len(cells) > len(pointCSVHeader) {
			for _, cell := range cells[len(pointCSVHeader):] {
				if cell != "" {
					return nil, errors.New("XLSX 包含未支持的列")
				}
			}
			cells = cells[:len(pointCSVHeader)]
		}
		for len(cells) < len(pointCSVHeader) {
			cells = append(cells, "")
		}
		if e := w.Write(cells); e != nil {
			return nil, e
		}
		if out.Len() > maxPointCSV {
			return nil, errors.New("解析后的表格过大")
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	if out.Len() > maxPointCSV {
		return nil, errors.New("解析后的表格过大")
	}
	return out.Bytes(), nil
}

// pointXLSXRows reads one workbook sheet into raw rows after the same
// hardening as pointXLSXAsCSV (no formulas, macros or external links; bounded
// cells and rows). Column shaping is left to callers so third-party template
// shapes can be detected before the canonical 17-column rules apply.
func pointXLSXRows(data []byte) ([][]string, error) {
	if err := validateXLSX(data); err != nil {
		return nil, err
	}
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{RawCellValue: true, UnzipSizeLimit: maxXLSXUncompressed, UnzipXMLSizeLimit: maxXLSXEntry})
	if err != nil {
		return nil, errors.New("无法读取 XLSX")
	}
	defer f.Close()
	sheets := f.GetSheetList()
	if len(sheets) != 1 {
		return nil, errors.New("XLSX 必须且只能包含一个工作表")
	}
	sheetRows, err := f.Rows(sheets[0])
	if err != nil {
		return nil, err
	}
	defer sheetRows.Close()
	var out [][]string
	remainingSlots, remainingText := maxPointXLSXSlots, maxXLSXUncompressed
	for sheetRows.Next() {
		if len(out) >= 10001 {
			return nil, errors.New("最多导入 10000 行")
		}
		cells, e := sheetRows.Columns(excelize.Options{RawCellValue: true})
		if e != nil {
			return nil, e
		}
		if len(cells) > maxPointXLSXColumns || len(cells) > remainingSlots {
			return nil, errors.New("XLSX 工作表列宽或单元格总数超限")
		}
		remainingSlots -= len(cells)
		for _, cell := range cells {
			if len(cell) > remainingText {
				return nil, errors.New("XLSX 展开后的单元格内容过大")
			}
			remainingText -= len(cell)
			if len(cell) > 65536 {
				return nil, errors.New("XLSX 单元格内容过长")
			}
		}
		out = append(out, cells)
	}
	if err = sheetRows.Error(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *server) pointTemplateXLSX(c *gin.Context) {
	f := excelize.NewFile()
	defer f.Close()
	for i, name := range pointCSVHeader {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if err := f.SetCellStr("Sheet1", cell, name); err != nil {
			fail(c, 500, "INTERNAL_ERROR", "生成模板失败")
			return
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "生成模板失败")
		return
	}
	c.Header("Content-Disposition", `attachment; filename="points-template.xlsx"`)
	c.Data(200, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", buf.Bytes())
}

// exportPointsXLSX writes every cell as a string. Excelize does not interpret
// strings beginning with '=' as formulas; users see the exact stored value.
func (s *server) exportPointsXLSX(c *gin.Context) {
	records, err := s.pointExportRows(c.Request.Context())
	if err != nil {
		if errors.Is(err, errExportTooLarge) {
			fail(c, 413, "LIMIT_EXCEEDED", "测点数据超过导出上限")
			return
		}
		fail(c, 500, "INTERNAL_ERROR", "导出测点失败")
		return
	}
	if len(records) > 10000 {
		fail(c, 413, "LIMIT_EXCEEDED", "XLSX 最多导出 10000 行，请使用 CSV 导出")
		return
	}
	f := excelize.NewFile()
	defer f.Close()
	w, err := f.NewStreamWriter("Sheet1")
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "生成 XLSX 失败")
		return
	}
	write := func(index int, row []string) error {
		values := make([]interface{}, len(row))
		for i, v := range row {
			values[i] = v
		}
		return w.SetRow("A"+strconv.Itoa(index), values)
	}
	if err = write(1, pointCSVHeader); err != nil {
		fail(c, 500, "INTERNAL_ERROR", "生成 XLSX 失败")
		return
	}
	for i, row := range records {
		if err = write(i+2, row); err != nil {
			fail(c, 500, "INTERNAL_ERROR", "生成 XLSX 失败")
			return
		}
	}
	if err = w.Flush(); err != nil {
		fail(c, 500, "INTERNAL_ERROR", "生成 XLSX 失败")
		return
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "生成 XLSX 失败")
		return
	}
	if buf.Len() > maxPointCSV {
		fail(c, 413, "LIMIT_EXCEEDED", "XLSX 超过 4 MiB 导出上限")
		return
	}
	// Ensure the generated package also fits the same bounded XLSX reader. This
	// prevents emitting a file that this installation cannot preview due to its
	// decompression, worksheet, or parsed-content limits.
	if _, err = pointXLSXAsCSV(buf.Bytes()); err != nil {
		fail(c, 413, "LIMIT_EXCEEDED", "XLSX 超出安全导入限制，请使用 CSV 导出")
		return
	}
	c.Header("Content-Disposition", `attachment; filename="points.xlsx"`)
	c.Data(200, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", buf.Bytes())
}
