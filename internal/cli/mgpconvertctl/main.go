// mgpconvertctl（scadactl mgp）用纯 Go 转换链路转换单个 MGP，输出与 Python 参考转换器
// 相同的文件集合。它用于本机对照、调试与离线转换；服务端导入走 internal/importer 的
// 同一入口。
//
// 默认拒绝写入已存在的输出目录；仅在显式 --force 时覆盖已知输出文件（不影响目录内
// 其它文件）。输出先写入唯一的临时目录，全部文件校验通过后再整体落盘。
package mgpconvertctl

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"mini-scada/internal/mgp"
)

// Run 执行 MGP 转换，args 为旧 `mgpconvert` 工具的 os.Args[1:]。
// 退出码：0 成功、1 运行失败、2 用法错误。
func Run(args []string) int {
	f := flag.NewFlagSet("mgpconvert", flag.ContinueOnError)
	input := f.String("input", "", "输入 MGP 文件")
	outDir := f.String("out", "", "输出目录（默认必须不存在；--force 时覆盖已知输出文件）")
	mode := f.String("mode", mgp.ModeEditable, "转换模式：editable/appearance/hybrid")
	force := f.Bool("force", false, "允许输出目录已存在，并覆盖同名输出文件")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *input == "" || *outDir == "" {
		fmt.Fprintln(os.Stderr, "用法: mgpconvert --input <file.mgp> --out <dir> --mode editable|appearance|hybrid [--force]")
		return 2
	}
	data, err := os.ReadFile(*input)
	if err != nil {
		return fail(err)
	}
	result, err := mgp.Convert(data, *mode)
	if err != nil {
		return fail(err)
	}
	files := map[string][]byte{
		"editable.ht.json": result.EditableHT,
		"preview.png":      result.PreviewPNG,
		"candidates.json":  result.CandidatesJSON,
		"diagnostics.json": result.DiagnosticsJSON,
	}
	if *mode == mgp.ModeAppearance || *mode == mgp.ModeHybrid {
		files["appearance.ht.json"] = result.AppearanceHT
	}
	manifestBytes, err := json.MarshalIndent(result.Manifest, "", "  ")
	if err != nil {
		return fail(err)
	}
	files["manifest.json"] = manifestBytes
	overwritten, err := commitOutput(*outDir, files, *force)
	if err != nil {
		return fail(err)
	}
	payload := map[string]any{"status": result.Manifest.Status, "files": len(files), "output": *outDir}
	if len(overwritten) > 0 {
		payload["overwritten"] = overwritten
	}
	encoded, _ := json.Marshal(payload)
	fmt.Println(string(encoded))
	return 0
}

// commitOutput 先把输出写到唯一临时目录并校验 manifest 摘要，然后整体落盘：
//   - 非 force：目标目录必须不存在，成功后 rename 临时目录，异常时不留下半成品；
//   - force：只覆盖清单中列出的已知文件名，目录内其它文件保持不变。
func commitOutput(outDir string, files map[string][]byte, force bool) ([]string, error) {
	if info, err := os.Lstat(outDir); err == nil {
		if !info.IsDir() {
			return nil, fmt.Errorf("输出路径已存在且不是目录: %s", outDir)
		}
		if !force {
			return nil, fmt.Errorf("输出目录已存在（如需覆盖已知输出文件请显式 --force）: %s", outDir)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	parent := filepath.Dir(outDir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return nil, err
	}
	staging, err := os.MkdirTemp(parent, ".mgpconvert-")
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(staging)
		}
	}()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(staging, name), content, 0o600); err != nil {
			return nil, err
		}
	}
	if err := verifyManifest(staging); err != nil {
		return nil, err
	}
	if !force {
		if err := os.Rename(staging, outDir); err != nil {
			return nil, fmt.Errorf("提交输出目录失败: %w", err)
		}
		committed = true
		return nil, nil
	}
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return nil, err
	}
	var overwritten []string
	for name := range files {
		target := filepath.Join(outDir, name)
		if _, err := os.Lstat(target); err == nil {
			overwritten = append(overwritten, name)
		}
		if err := os.Rename(filepath.Join(staging, name), target); err != nil {
			return nil, err
		}
	}
	_ = os.RemoveAll(staging)
	committed = true
	return overwritten, nil
}

func verifyManifest(dir string) error {
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return err
	}
	var manifest mgp.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return fmt.Errorf("转换清单无效: %w", err)
	}
	seen := map[string]bool{}
	for _, file := range manifest.Files {
		seen[file.Name] = true
		data, err := os.ReadFile(filepath.Join(dir, file.Name))
		if err != nil {
			return fmt.Errorf("输出文件缺失 %s: %w", file.Name, err)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != file.SHA256 || int64(len(data)) != file.Size {
			return fmt.Errorf("输出文件校验失败 %s", file.Name)
		}
	}
	for _, name := range []string{"editable.ht.json", "preview.png", "candidates.json", "diagnostics.json"} {
		if !seen[name] {
			return fmt.Errorf("清单缺少 %s", name)
		}
	}
	return nil
}

func fail(err error) int {
	fmt.Fprintf(os.Stderr, "mgpconvert: %v\n", err)
	return 1
}
