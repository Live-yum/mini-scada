// mgp-ht-export converts one MGP into a HT resource ZIP without GDI+.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"mini-scada/internal/mgp"
)

func main() {
	input := flag.String("input", "", "source MGP file")
	output := flag.String("output", "", "new ZIP file; existing files are not overwritten")
	root := flag.String("root", "MGP_页面导入", "HT target folder")
	name := flag.String("name", "", "screen name (defaults to input filename)")
	mode := flag.String("mode", mgp.ModeEditable, "editable or appearance")
	flag.Parse()
	if err := run(*input, *output, *root, *name, *mode); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(input, output, root, name, mode string) error {
	if input == "" || output == "" {
		return fmt.Errorf("必须指定 -input 和 -output")
	}
	if mode != mgp.ModeEditable && mode != mgp.ModeAppearance {
		return fmt.Errorf("mode 仅支持 editable 或 appearance")
	}
	file, err := os.Open(input)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(file, 50<<20+1))
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if len(data) > 50<<20 {
		return fmt.Errorf("MGP 文件超过 50 MiB")
	}
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(input), filepath.Ext(input))
	}
	result, err := mgp.Convert(data, mode)
	if err != nil {
		return err
	}
	archive, err := mgp.HTPackage(result, root, name, mode)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = out.Write(archive)
	closeErr = out.Close()
	if err != nil {
		return fmt.Errorf("写入不完整，检查输出文件 %s: %w", output, err)
	}
	if closeErr != nil {
		return closeErr
	}
	fmt.Fprintf(os.Stderr, "状态 %s；源 %d/%d 对象；转换诊断输出到标准输出，动态及未支持项不能视为完整还原。\n", result.Manifest.Status, result.Manifest.Parsed, result.Manifest.Expected)
	if _, err := os.Stdout.Write(result.DiagnosticsJSON); err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout)
	if err != nil {
		return err
	}
	return nil
}
