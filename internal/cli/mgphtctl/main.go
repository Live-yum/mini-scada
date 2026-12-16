// Package mgphtctl implements the offline single-page HT resource ZIP CLI.
package mgphtctl

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"mini-scada/internal/mgp"
)

// Run keeps the independent mgp-ht-export command's flags and exit codes.
func Run(args []string) int {
	return runArgs(args, os.Stdout, os.Stderr)
}

func runArgs(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("mgp-ht-export", flag.ContinueOnError)
	flags.SetOutput(stderr)
	input := flags.String("input", "", "source MGP file")
	output := flags.String("output", "", "new ZIP file; existing files are not overwritten")
	root := flags.String("root", "MGP_页面导入", "HT target folder")
	name := flags.String("name", "", "screen name (defaults to input filename)")
	mode := flags.String("mode", mgp.ModeEditable, "editable or appearance")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := run(*input, *output, *root, *name, *mode, stdout, stderr); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func run(input, output, root, name, mode string, stdout, stderr io.Writer) error {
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
	if err := writeHTArchive(output, func(dst io.Writer) error {
		return mgp.WriteHTPackage(dst, result, root, name, mode)
	}); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "状态 %s；源 %d/%d 对象；转换诊断输出到标准输出，动态及未支持项不能视为完整还原。\n", result.Manifest.Status, result.Manifest.Parsed, result.Manifest.Expected)
	if _, err := stdout.Write(result.DiagnosticsJSON); err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout)
	if err != nil {
		return err
	}
	return nil
}

// Stage in the destination directory, so atomic no-replace publication never
// crosses filesystems. No partial ZIP is published at the requested filename.
func writeHTArchive(output string, write func(io.Writer) error) error {
	out, err := os.CreateTemp(filepath.Dir(output), ".mgp-ht-*.tmp")
	if err != nil {
		return err
	}
	staging := out.Name()
	defer os.Remove(staging)
	defer out.Close()
	writeErr := write(out)
	closeErr := out.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return publishHTArchive(staging, output)
}
