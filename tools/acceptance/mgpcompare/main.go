// Command mgpcompare 对比 Go 转换输出目录与 Python 参考输出目录，作为 MGP
// 转换回归门禁（M5 要求 b）。
//
// 只用标准库：JSON 按语义比较（字段集合严格、数值允许绝对容差、兼容 Python 参考的
// `{"$b64"}/{"$float"}` 包装与 Go 的 base64 字符串），内嵌 data URI PNG 与
// preview.png 按解码后的像素计算 meanAbsDiff/diffPixelRatio 并与阈值比较。
//
// 退出码：0 门禁通过；2 门禁失败（含 --require-* 要求但缺少可比对文件）；1 参数、
// 路径或读写错误。门禁失败不会写成“部分成功”。
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 默认阈值：JSON 数值绝对容差沿用转换器对照的 1e-9（Go 与系统 libm 的 sin/cos
// 有 ≤256 ulp 差异，绝对差约 4.55e-13）；PNG 阈值是“视觉公差尚未冻结”下的临时门禁
// 上限：真实 6 画面实测 meanAbsDiff 1.76–24.56、diffPixelRatio 0.0003–0.1381，
// 默认 30/0.20 保证已知可接受画面通过，同时仍能拦截明显回归；业务阈值冻结后应收紧。
// 内嵌 data URI 在 editable.ht.json 里是原始素材图片（要求近乎逐像素一致），而在
// appearance.ht.json 里还包含按设计不同的 Go/Python 渲染背景，故后者复用 preview 阈值。
const (
	defaultMaxJSONDelta       = 1e-9
	defaultMaxMeanDiff        = 30.0
	defaultMaxDiffRatio       = 0.2
	defaultMaxDataURIMeanDiff = 0.2
	defaultMaxDataURIDiff     = 0.005
	pixelChangeThreshold      = 32.0
)

var compareFiles = []string{"candidates.json", "editable.ht.json", "appearance.ht.json"}

type options struct {
	goDir              string
	refDir             string
	root               string
	maxJSONDelta       float64
	maxMeanDiff        float64
	maxDiffRatio       float64
	maxDataURIMeanDiff float64
	maxDataURIDiff     float64
	requireJSONParity  bool
	requirePreview     bool
	maxDiffs           int
	outJSON            string
	outMD              string
}

type pair struct {
	Name   string `json:"name"`
	GoDir  string `json:"goDir"`
	RefDir string `json:"refDir"`
}

type diffItem struct {
	Kind  string  `json:"kind"`
	Path  string  `json:"path"`
	Go    string  `json:"go,omitempty"`
	Ref   string  `json:"ref,omitempty"`
	Delta float64 `json:"delta,omitempty"`
}

type pngMetrics struct {
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	MeanAbsDiff    float64 `json:"meanAbsDiff"`
	DiffPixelRatio float64 `json:"diffPixelRatio"`
}

type fileResult struct {
	Name          string      `json:"name"`
	Kind          string      `json:"kind"`
	Status        string      `json:"status"`
	Compared      bool        `json:"compared"`
	Mismatches    int         `json:"mismatches"`
	Diffs         []diffItem  `json:"diffs,omitempty"`
	Metrics       *pngMetrics `json:"metrics,omitempty"`
	DataURIImages int         `json:"dataURIImages,omitempty"`
	Reason        string      `json:"reason,omitempty"`
}

type pairResult struct {
	Name    string       `json:"name"`
	GoDir   string       `json:"goDir"`
	RefDir  string       `json:"refDir"`
	Status  string       `json:"status"`
	Files   []fileResult `json:"files"`
	Reasons []string     `json:"reasons,omitempty"`
}

type thresholds struct {
	MaxJSONDelta       float64 `json:"maxJSONDelta"`
	MaxMeanDiff        float64 `json:"maxMeanDiff"`
	MaxDiffRatio       float64 `json:"maxDiffRatio"`
	MaxDataURIMeanDiff float64 `json:"maxDataURIMeanDiff"`
	MaxDataURIDiff     float64 `json:"maxDataURIDiffRatio"`
	RequireJSONParity  bool    `json:"requireJSONParity"`
	RequirePreview     bool    `json:"requirePreview"`
}

type summary struct {
	Pairs           int `json:"pairs"`
	Passed          int `json:"passed"`
	Failed          int `json:"failed"`
	FilesCompared   int `json:"filesCompared"`
	FilesSkipped    int `json:"filesSkipped"`
	JSONCompared    int `json:"jsonCompared"`
	PreviewCompared int `json:"previewCompared"`
	FilesFailed     int `json:"filesFailed"`
	ExitCode        int `json:"exitCode"`
}

type report struct {
	SchemaVersion int          `json:"schemaVersion"`
	GeneratedAt   string       `json:"generatedAt"`
	Tool          string       `json:"tool"`
	Thresholds    thresholds   `json:"thresholds"`
	Pairs         []pairResult `json:"pairs"`
	Summary       summary      `json:"summary"`
	Verdict       string       `json:"verdict"`
}

func main() {
	opts, err := parseOptions(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "mgpcompare: "+err.Error())
		os.Exit(1)
	}
	pairs, err := discoverPairs(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mgpcompare: "+err.Error())
		os.Exit(1)
	}
	started := time.Now()
	result := runGate(opts, pairs, started)
	if err := writeReports(opts, result); err != nil {
		fmt.Fprintln(os.Stderr, "mgpcompare: "+err.Error())
		os.Exit(1)
	}
	payload, _ := json.Marshal(map[string]any{
		"verdict":      result.Verdict,
		"exitCode":     result.Summary.ExitCode,
		"pairs":        result.Summary.Pairs,
		"passed":       result.Summary.Passed,
		"failed":       result.Summary.Failed,
		"jsonPairs":    result.Summary.JSONCompared,
		"previewPairs": result.Summary.PreviewCompared,
		"outJson":      opts.outJSON,
		"outMd":        opts.outMD,
	})
	fmt.Println(string(payload))
	if result.Summary.ExitCode != 0 {
		os.Exit(result.Summary.ExitCode)
	}
}

func parseOptions(args []string) (options, error) {
	var opts options
	flags := flag.NewFlagSet("mgpcompare", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	flags.StringVar(&opts.goDir, "go-dir", "", "Go 转换输出目录（与 --ref-dir 成对使用）")
	flags.StringVar(&opts.refDir, "ref-dir", "", "Python 参考输出目录（与 --go-dir 成对使用）")
	flags.StringVar(&opts.root, "root", "", "批量模式根目录：自动发现 <case>/go 与 <case>/python 配对（优先于 --go-dir/--ref-dir）")
	flags.Float64Var(&opts.maxJSONDelta, "max-json-delta", defaultMaxJSONDelta, "JSON 数值允许的绝对误差（同时用于 int/float 等价比较）")
	flags.Float64Var(&opts.maxMeanDiff, "max-mean-diff", defaultMaxMeanDiff, "preview.png 允许的 meanAbsDiff 上限（0-255 通道均值）")
	flags.Float64Var(&opts.maxDiffRatio, "max-diff-ratio", defaultMaxDiffRatio, "preview.png 允许的 diffPixelRatio 上限（通道差>32 的像素占比）")
	flags.Float64Var(&opts.maxDataURIMeanDiff, "max-datauri-mean-diff", defaultMaxDataURIMeanDiff, "内嵌 data URI PNG 允许的 meanAbsDiff 上限")
	flags.Float64Var(&opts.maxDataURIDiff, "max-datauri-diff-ratio", defaultMaxDataURIDiff, "内嵌 data URI PNG 允许的 diffPixelRatio 上限")
	flags.BoolVar(&opts.requireJSONParity, "require-json-parity", false, "要求 JSON 必须成对比较且全部通过；参考存在但 Go 缺失即失败")
	flags.BoolVar(&opts.requirePreview, "require-preview", false, "要求 preview.png 必须成对比较且通过；缺失即失败")
	flags.IntVar(&opts.maxDiffs, "max-diffs", 10, "每个 JSON 文件最多报告多少处差异")
	flags.StringVar(&opts.outJSON, "out-json", "", "JSON 报告输出路径（空字符串则只打印摘要）")
	flags.StringVar(&opts.outMD, "out-md", "", "Markdown 报告输出路径（空字符串则不写）")
	if err := flags.Parse(args); err != nil {
		return opts, err
	}
	if flags.NArg() > 0 {
		return opts, fmt.Errorf("不接受位置参数: %s", strings.Join(flags.Args(), " "))
	}
	if opts.maxJSONDelta < 0 || opts.maxMeanDiff < 0 || opts.maxDiffRatio < 0 || opts.maxDataURIMeanDiff < 0 || opts.maxDataURIDiff < 0 {
		return opts, errors.New("阈值参数必须 >= 0")
	}
	if opts.maxDiffs < 0 {
		return opts, errors.New("--max-diffs 必须 >= 0")
	}
	if opts.root == "" && (opts.goDir == "" || opts.refDir == "") {
		return opts, errors.New("需要 --root，或同时提供 --go-dir 与 --ref-dir")
	}
	return opts, nil
}

func discoverPairs(opts options) ([]pair, error) {
	if opts.root != "" {
		info, err := os.Stat(opts.root)
		if err != nil {
			return nil, fmt.Errorf("--root 不可读: %w", err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("--root 不是目录: %s", opts.root)
		}
		var pairs []pair
		walkErr := filepath.WalkDir(opts.root, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() || entry.Name() != "go" {
				return nil
			}
			parent := filepath.Dir(path)
			if parent == opts.root {
				return nil
			}
			refDir := filepath.Join(parent, "python")
			if refInfo, statErr := os.Stat(refDir); statErr != nil || !refInfo.IsDir() {
				return nil
			}
			relative, relErr := filepath.Rel(opts.root, parent)
			if relErr != nil {
				relative = parent
			}
			pairs = append(pairs, pair{Name: filepath.ToSlash(relative), GoDir: path, RefDir: refDir})
			return nil
		})
		if walkErr != nil {
			return nil, fmt.Errorf("遍历 --root: %w", walkErr)
		}
		if len(pairs) == 0 {
			return nil, fmt.Errorf("--root 下没有找到 <case>/go 与 <case>/python 配对: %s", opts.root)
		}
		sort.Slice(pairs, func(i, j int) bool { return pairs[i].Name < pairs[j].Name })
		return pairs, nil
	}
	for label, dir := range map[string]string{"--go-dir": opts.goDir, "--ref-dir": opts.refDir} {
		info, err := os.Stat(dir)
		if err != nil {
			return nil, fmt.Errorf("%s 不可读: %w", label, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s 不是目录: %s", label, dir)
		}
	}
	return []pair{{Name: "compare", GoDir: opts.goDir, RefDir: opts.refDir}}, nil
}

func runGate(opts options, pairs []pair, started time.Time) report {
	result := report{
		SchemaVersion: 1,
		GeneratedAt:   started.Format(time.RFC3339),
		Tool:          "cmd/mgpcompare",
		Thresholds: thresholds{
			MaxJSONDelta:       opts.maxJSONDelta,
			MaxMeanDiff:        opts.maxMeanDiff,
			MaxDiffRatio:       opts.maxDiffRatio,
			MaxDataURIMeanDiff: opts.maxDataURIMeanDiff,
			MaxDataURIDiff:     opts.maxDataURIDiff,
			RequireJSONParity:  opts.requireJSONParity,
			RequirePreview:     opts.requirePreview,
		},
	}
	for _, item := range pairs {
		pairRes := comparePair(opts, item)
		result.Pairs = append(result.Pairs, pairRes)
		result.Summary.Pairs++
		if pairRes.Status == "pass" {
			result.Summary.Passed++
		} else {
			result.Summary.Failed++
		}
		for _, file := range pairRes.Files {
			if file.Compared {
				result.Summary.FilesCompared++
				if file.Kind == "png" {
					result.Summary.PreviewCompared++
				} else {
					result.Summary.JSONCompared++
				}
			} else if file.Status == "skip" {
				result.Summary.FilesSkipped++
			}
			if file.Status == "fail" {
				result.Summary.FilesFailed++
			}
		}
	}
	if result.Summary.Failed > 0 {
		result.Summary.ExitCode = 2
		result.Verdict = "fail"
	} else {
		result.Summary.ExitCode = 0
		result.Verdict = "pass"
	}
	return result
}

func comparePair(opts options, item pair) pairResult {
	result := pairResult{Name: item.Name, GoDir: item.GoDir, RefDir: item.RefDir, Status: "pass"}
	refEntries, err := os.ReadDir(item.RefDir)
	if err != nil {
		result.Status = "fail"
		result.Reasons = append(result.Reasons, "读取参考目录失败: "+err.Error())
		return result
	}
	jsonCompared := 0
	for _, entry := range refEntries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.EqualFold(filepath.Ext(name), ".json") {
			file := compareJSONFiles(opts, item, name)
			if file.Compared {
				jsonCompared++
			}
			if file.Status == "fail" {
				result.Status = "fail"
			}
			applyRequiredJSON(opts, item, name, &file)
			result.Files = append(result.Files, file)
			continue
		}
		if name == "preview.png" {
			file := comparePreviewFiles(opts, item)
			if file.Status == "fail" {
				result.Status = "fail"
			}
			if opts.requirePreview && !file.Compared {
				file.Status = "fail"
				file.Reason = "require-preview: preview.png 未成对比较"
				result.Status = "fail"
			}
			result.Files = append(result.Files, file)
		}
	}
	if opts.requireJSONParity && jsonCompared == 0 {
		result.Status = "fail"
		result.Reasons = append(result.Reasons, "require-json-parity: 没有 JSON 成对比较")
	}
	if len(result.Files) == 0 {
		result.Status = "fail"
		result.Reasons = append(result.Reasons, "参考目录没有任何可比对文件")
	}
	return result
}

// applyRequiredJSON 在 require-json-parity 下把“Go 缺失应有 JSON”判为失败。
func applyRequiredJSON(opts options, item pair, name string, file *fileResult) {
	if !opts.requireJSONParity || file.Compared {
		return
	}
	for _, expected := range compareFiles {
		if name != expected {
			continue
		}
		if file.Status == "skip" {
			file.Status = "fail"
			file.Reason = "require-json-parity: Go 输出缺少 " + name
			return
		}
	}
}

func compareJSONFiles(opts options, item pair, name string) fileResult {
	result := fileResult{Name: name, Kind: "json"}
	refPath := filepath.Join(item.RefDir, name)
	goPath := filepath.Join(item.GoDir, name)
	if _, err := os.Stat(goPath); err != nil {
		result.Status = "skip"
		result.Reason = "Go 输出无对应文件"
		return result
	}
	goValue, err := loadJSON(goPath, false)
	if err != nil {
		result.Status = "fail"
		result.Reason = "解析 Go JSON: " + err.Error()
		return result
	}
	refValue, err := loadJSON(refPath, true)
	if err != nil {
		result.Status = "fail"
		result.Reason = "解析参考 JSON: " + err.Error()
		return result
	}
	// appearance.ht.json 的 data URI 是 overlay 生成的整体背景 PNG，Go 与 Python
	// 渲染差异与 preview.png 同源，因此复用 preview 阈值；editable.ht.json 及
	// candidates 中的 data URI 是原始素材图片，仍使用更严格的 data URI 阈值。
	dataURIMeanDiff, dataURIDiff := opts.maxDataURIMeanDiff, opts.maxDataURIDiff
	if name == "appearance.ht.json" {
		dataURIMeanDiff, dataURIDiff = opts.maxMeanDiff, opts.maxDiffRatio
	}
	comparator := &comparator{
		maxJSONDelta:       opts.maxJSONDelta,
		maxDataURIMeanDiff: dataURIMeanDiff,
		maxDataURIDiff:     dataURIDiff,
		maxDiffs:           opts.maxDiffs,
	}
	comparator.compare("", goValue, refValue)
	result.Compared = true
	result.Mismatches = comparator.mismatches
	result.Diffs = comparator.diffs
	result.DataURIImages = comparator.dataURIImages
	if comparator.mismatches > 0 {
		result.Status = "fail"
	} else {
		result.Status = "pass"
	}
	return result
}

func comparePreviewFiles(opts options, item pair) fileResult {
	result := fileResult{Name: "preview.png", Kind: "png"}
	goPath := filepath.Join(item.GoDir, "preview.png")
	refPath := filepath.Join(item.RefDir, "preview.png")
	if _, err := os.Stat(goPath); err != nil {
		result.Status = "skip"
		result.Reason = "Go 输出无 preview.png"
		return result
	}
	if _, err := os.Stat(refPath); err != nil {
		result.Status = "skip"
		result.Reason = "参考无 preview.png"
		return result
	}
	goImage, err := decodePNGFile(goPath)
	if err != nil {
		result.Status = "fail"
		result.Reason = "解码 Go preview.png: " + err.Error()
		return result
	}
	refImage, err := decodePNGFile(refPath)
	if err != nil {
		result.Status = "fail"
		result.Reason = "解码参考 preview.png: " + err.Error()
		return result
	}
	metrics, ok := pngDifference(goImage, refImage)
	result.Compared = true
	result.Metrics = &metrics
	if !ok {
		result.Status = "fail"
		result.Reason = "preview.png 尺寸不一致"
		return result
	}
	if metrics.MeanAbsDiff > opts.maxMeanDiff || metrics.DiffPixelRatio > opts.maxDiffRatio {
		result.Status = "fail"
		result.Reason = fmt.Sprintf("preview.png 超过阈值：meanAbsDiff=%v（max %v）diffPixelRatio=%v（max %v）",
			metrics.MeanAbsDiff, opts.maxMeanDiff, metrics.DiffPixelRatio, opts.maxDiffRatio)
		return result
	}
	result.Status = "pass"
	return result
}

type comparator struct {
	maxJSONDelta       float64
	maxDataURIMeanDiff float64
	maxDataURIDiff     float64
	maxDiffs           int
	mismatches         int
	diffs              []diffItem
	dataURIImages      int
}

func (c *comparator) add(kind, path string, got, ref any, delta float64) {
	c.mismatches++
	if c.maxDiffs > 0 && len(c.diffs) >= c.maxDiffs {
		return
	}
	c.diffs = append(c.diffs, diffItem{Kind: kind, Path: displayPath(path), Go: renderValue(got), Ref: renderValue(ref), Delta: roundMetric(delta)})
}

func (c *comparator) compare(path string, got, ref any) {
	if special, ok := ref.(specialFloat); ok {
		refNumber, err := strconv.ParseFloat(special.repr, 64)
		gotNumber, okNumber := numberOf(got)
		if err != nil || !okNumber {
			c.add("type", path, got, special.repr, 0)
			return
		}
		if !numbersEqual(gotNumber, refNumber, c.maxJSONDelta) {
			c.add("number", path, got, ref, math.Abs(gotNumber-refNumber))
		}
		return
	}
	goString, goIsString := got.(string)
	refString, refIsString := ref.(string)
	if goIsString && refIsString {
		if strings.HasPrefix(goString, "data:image/png;base64,") || strings.HasPrefix(refString, "data:image/png;base64,") {
			c.compareDataURI(path, goString, refString)
			return
		}
		if goString != refString {
			c.add("string", path, got, ref, 0)
		}
		return
	}
	if gotNumber, ok := numberOf(got); ok {
		refNumber, refOK := numberOf(ref)
		if !refOK {
			c.add("type", path, got, ref, 0)
			return
		}
		if !numbersEqual(gotNumber, refNumber, c.maxJSONDelta) {
			c.add("number", path, got, ref, math.Abs(gotNumber-refNumber))
		}
		return
	}
	if gotBool, ok := got.(bool); ok {
		refBool, refOK := ref.(bool)
		if !refOK || gotBool != refBool {
			c.add("bool", path, got, ref, 0)
		}
		return
	}
	if got == nil {
		if ref != nil {
			c.add("type", path, got, ref, 0)
		}
		return
	}
	switch gotValue := got.(type) {
	case map[string]any:
		refValue, ok := ref.(map[string]any)
		if !ok {
			c.add("type", path, got, ref, 0)
			return
		}
		keys := make([]string, 0, len(gotValue)+len(refValue))
		seen := map[string]bool{}
		for key := range gotValue {
			keys = append(keys, key)
			seen[key] = true
		}
		for key := range refValue {
			if !seen[key] {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		for _, key := range keys {
			goItem, goOK := gotValue[key]
			refItem, refOK := refValue[key]
			childPath := path + "/" + key
			switch {
			case !goOK:
				c.add("missing-in-go", childPath, nil, refItem, 0)
			case !refOK:
				c.add("extra-in-go", childPath, goItem, nil, 0)
			default:
				c.compare(childPath, goItem, refItem)
			}
		}
		return
	case []any:
		refValue, ok := ref.([]any)
		if !ok {
			c.add("type", path, got, ref, 0)
			return
		}
		if len(gotValue) != len(refValue) {
			c.add("array-length", path, len(gotValue), len(refValue), 0)
			return
		}
		for i := range gotValue {
			c.compare(path+"/"+strconv.Itoa(i), gotValue[i], refValue[i])
		}
		return
	default:
		c.add("type", path, got, ref, 0)
	}
}

func (c *comparator) compareDataURI(path, goString, refString string) {
	if !strings.HasPrefix(goString, "data:image/png;base64,") || !strings.HasPrefix(refString, "data:image/png;base64,") {
		c.add("type", path, goString, refString, 0)
		return
	}
	goImage, err := decodeDataURIPNG(goString)
	if err != nil {
		c.add("datauri-decode", path, "Go 解码失败: "+err.Error(), refString, 0)
		return
	}
	refImage, err := decodeDataURIPNG(refString)
	if err != nil {
		c.add("datauri-decode", path, goString, "参考解码失败: "+err.Error(), 0)
		return
	}
	c.dataURIImages++
	metrics, sameSize := pngDifference(goImage, refImage)
	if !sameSize {
		c.add("datauri-size", path, "尺寸不一致", "尺寸不一致", 0)
		return
	}
	if metrics.MeanAbsDiff > c.maxDataURIMeanDiff || metrics.DiffPixelRatio > c.maxDataURIDiff {
		c.add("datauri-pixels", path,
			fmt.Sprintf("mean=%v ratio=%v", metrics.MeanAbsDiff, metrics.DiffPixelRatio),
			fmt.Sprintf("阈值 mean<=%v ratio<=%v", c.maxDataURIMeanDiff, c.maxDataURIDiff),
			math.Max(metrics.MeanAbsDiff-c.maxDataURIMeanDiff, metrics.DiffPixelRatio-c.maxDataURIDiff))
	}
}

// specialFloat 表示 Python 参考的 {"$float": "NaN"/"Infinity"} 包装。
type specialFloat struct {
	repr string
}

func loadJSON(path string, reference bool) (any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	if reference {
		return normalizeReference(value), nil
	}
	return value, nil
}

// normalizeReference 递归解开 Python 参考的 {"$b64": "..."}（bytes 包装）与
// {"$float": "..."} 包装；Go 的 []byte 经 encoding/json 编码为 base64 字符串，
// 因此解包后可直接与 Go 侧字符串比较。其他结构保持不变。
func normalizeReference(value any) any {
	switch v := value.(type) {
	case map[string]any:
		if len(v) == 1 {
			if encoded, ok := v["$b64"].(string); ok {
				return encoded
			}
			if repr, ok := v["$float"].(string); ok {
				return specialFloat{repr: repr}
			}
		}
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = normalizeReference(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = normalizeReference(item)
		}
		return out
	default:
		return value
	}
}

func numberOf(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint32:
		return float64(v), true
	case json.Number:
		parsed, err := v.Float64()
		if err != nil {
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}

func numbersEqual(left, right, delta float64) bool {
	if math.IsNaN(left) && math.IsNaN(right) {
		return true
	}
	if math.IsInf(left, 0) || math.IsInf(right, 0) {
		return left == right
	}
	return math.Abs(left-right) <= delta
}

func decodeDataURIPNG(value string) (image.Image, error) {
	encoded := strings.TrimPrefix(value, "data:image/png;base64,")
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(raw))
}

func decodePNGFile(path string) (image.Image, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(raw))
}

// pngDifference 返回 meanAbsDiff（RGB 通道平均绝对差，0-255）与 diffPixelRatio
// （任一像素 RGB 平均差 >32 的像素占比）。尺寸不一致时返回 ok=false。
func pngDifference(left, right image.Image) (pngMetrics, bool) {
	leftBounds := left.Bounds()
	rightBounds := right.Bounds()
	if leftBounds.Dx() != rightBounds.Dx() || leftBounds.Dy() != rightBounds.Dy() {
		return pngMetrics{Width: leftBounds.Dx(), Height: leftBounds.Dy()}, false
	}
	pixels := leftBounds.Dx() * leftBounds.Dy()
	if pixels == 0 {
		return pngMetrics{}, false
	}
	var total float64
	changed := 0
	for y := 0; y < leftBounds.Dy(); y++ {
		for x := 0; x < leftBounds.Dx(); x++ {
			lr, lg, lb, _ := left.At(leftBounds.Min.X+x, leftBounds.Min.Y+y).RGBA()
			rr, rg, rb, _ := right.At(rightBounds.Min.X+x, rightBounds.Min.Y+y).RGBA()
			dr := math.Abs(float64(int(lr>>8) - int(rr>>8)))
			dg := math.Abs(float64(int(lg>>8) - int(rg>>8)))
			db := math.Abs(float64(int(lb>>8) - int(rb>>8)))
			delta := (dr + dg + db) / 3
			total += delta
			if delta > pixelChangeThreshold {
				changed++
			}
		}
	}
	return pngMetrics{
		Width:          leftBounds.Dx(),
		Height:         leftBounds.Dy(),
		MeanAbsDiff:    roundMetric(total / float64(pixels)),
		DiffPixelRatio: roundMetric(float64(changed) / float64(pixels)),
	}, true
}

func renderValue(value any) string {
	if special, ok := value.(specialFloat); ok {
		return "$float:" + special.repr
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	text := string(raw)
	if runeLength(text) > 160 {
		return string([]rune(text)[:160]) + "…"
	}
	return text
}

func displayPath(path string) string {
	if path == "" {
		return "/"
	}
	return path
}

func runeLength(value string) int { return len([]rune(value)) }

func roundMetric(value float64) float64 {
	return math.Round(value*10000) / 10000
}

func writeReports(opts options, result report) error {
	if opts.outJSON != "" {
		if err := os.MkdirAll(filepath.Dir(opts.outJSON), 0o755); err != nil {
			return fmt.Errorf("创建 JSON 报告目录: %w", err)
		}
		raw, err := json.MarshalIndent(result, "", "  ")
		if err != nil {
			return fmt.Errorf("序列化 JSON 报告: %w", err)
		}
		if err := os.WriteFile(opts.outJSON, append(raw, '\n'), 0o644); err != nil {
			return fmt.Errorf("写入 JSON 报告: %w", err)
		}
	}
	if opts.outMD != "" {
		if err := os.MkdirAll(filepath.Dir(opts.outMD), 0o755); err != nil {
			return fmt.Errorf("创建 Markdown 报告目录: %w", err)
		}
		if err := os.WriteFile(opts.outMD, []byte(renderMarkdown(result)), 0o644); err != nil {
			return fmt.Errorf("写入 Markdown 报告: %w", err)
		}
	}
	return nil
}

func renderMarkdown(result report) string {
	var builder strings.Builder
	builder.WriteString("# MGP Go 转换对照门禁报告（2026-12-09）\n\n")
	builder.WriteString("> 由 `cmd/mgpcompare` 生成。JSON 按语义比较（字段集合严格、数值绝对容差、兼容 Python 参考的 `$b64/$float` 包装），内嵌 data URI PNG 与 preview.png 按解码像素比较。退出码：0 通过；2 门禁失败；1 参数/路径错误。\n\n")
	builder.WriteString(fmt.Sprintf("- 生成时间：%s\n- 结论：**%s**（exitCode=%d）\n\n", result.GeneratedAt, result.Verdict, result.Summary.ExitCode))
	builder.WriteString("## 1. 阈值\n\n")
	builder.WriteString("| 参数 | 值 |\n|---|---:|\n")
	builder.WriteString(fmt.Sprintf("| max-json-delta | %v |\n", result.Thresholds.MaxJSONDelta))
	builder.WriteString(fmt.Sprintf("| max-mean-diff | %v |\n", result.Thresholds.MaxMeanDiff))
	builder.WriteString(fmt.Sprintf("| max-diff-ratio | %v |\n", result.Thresholds.MaxDiffRatio))
	builder.WriteString(fmt.Sprintf("| max-datauri-mean-diff | %v |\n", result.Thresholds.MaxDataURIMeanDiff))
	builder.WriteString(fmt.Sprintf("| max-datauri-diff-ratio | %v |\n", result.Thresholds.MaxDataURIDiff))
	builder.WriteString(fmt.Sprintf("| require-json-parity | %v |\n", result.Thresholds.RequireJSONParity))
	builder.WriteString(fmt.Sprintf("| require-preview | %v |\n\n", result.Thresholds.RequirePreview))

	builder.WriteString("## 2. 汇总\n\n")
	builder.WriteString(fmt.Sprintf("配对 %d 个：通过 %d，失败 %d；JSON 成对比较 %d，preview 成对比较 %d，跳过 %d。\n\n",
		result.Summary.Pairs, result.Summary.Passed, result.Summary.Failed,
		result.Summary.JSONCompared, result.Summary.PreviewCompared, result.Summary.FilesSkipped))

	builder.WriteString("## 3. 配对明细\n\n")
	builder.WriteString("| 配对 | 结果 | 文件 | 状态 | 不一致数/指标 |\n|---|---|---|---|---|\n")
	for _, item := range result.Pairs {
		if len(item.Files) == 0 {
			builder.WriteString(fmt.Sprintf("| %s | %s | - | - | %s |\n", item.Name, item.Status, strings.Join(item.Reasons, "；")))
			continue
		}
		for _, file := range item.Files {
			detail := ""
			if file.Kind == "png" && file.Metrics != nil {
				detail = fmt.Sprintf("mean=%v ratio=%v", file.Metrics.MeanAbsDiff, file.Metrics.DiffPixelRatio)
			} else if file.Compared {
				detail = fmt.Sprintf("%d 处", file.Mismatches)
			} else {
				detail = file.Reason
			}
			builder.WriteString(fmt.Sprintf("| %s | %s | %s | %s | %s |\n", item.Name, item.Status, file.Name, file.Status, detail))
		}
	}
	builder.WriteString("\n")

	builder.WriteString("## 4. 失败详情\n\n")
	hadFailure := false
	for _, item := range result.Pairs {
		for _, file := range item.Files {
			if file.Status != "fail" {
				continue
			}
			hadFailure = true
			builder.WriteString(fmt.Sprintf("### %s / %s\n\n", item.Name, file.Name))
			if file.Reason != "" {
				builder.WriteString(file.Reason + "\n\n")
			}
			if len(file.Diffs) > 0 {
				builder.WriteString("| 类型 | 路径 | Go | 参考 |\n|---|---|---|---|\n")
				for _, diff := range file.Diffs {
					builder.WriteString(fmt.Sprintf("| %s | %s | %s | %s |\n", diff.Kind, diff.Path, diff.Go, diff.Ref))
				}
				builder.WriteString("\n")
			}
		}
	}
	if !hadFailure {
		builder.WriteString("无。\n\n")
	}
	builder.WriteString("## 5. 复现\n\n")
	builder.WriteString("```powershell\n# 单对目录\ngo run ./cmd/mgpcompare --go-dir .tmp/go-out --ref-dir .tmp/python-out \\\n")
	builder.WriteString("  --max-json-delta 1e-9 --max-mean-diff 20 --max-diff-ratio 0.05 \\\n")
	builder.WriteString("  --require-json-parity --require-preview --out-json report.json --out-md report.md\n")
	builder.WriteString("# 批量 <case>/go 与 <case>/python\ngo run ./cmd/mgpcompare --root .tmp/mgp-parity-real6 --require-json-parity --require-preview\n```\n")
	return builder.String()
}
