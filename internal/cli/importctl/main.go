// importctl reports and optionally removes retained import originals.
// Originals are immutable upload bytes kept per batch; this tool only deletes
// files for terminal batches older than a grace period, or unreferenced files.
// Dry-run is the default and -apply requires a typed confirmation.
package importctl

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var batchPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

type fileRow struct {
	name, storage, status string
	size, updatedMS       int64
}

type store interface {
	Files() (map[string]fileRow, error)
}

type sqliteStore struct{ db *sql.DB }

func (s sqliteStore) Files() (map[string]fileRow, error) {
	rows, err := s.db.Query("SELECT f.batch_id,f.name,f.size_bytes,f.storage_key,b.status,b.updated_ms FROM import_files f JOIN import_batches b ON b.id=f.batch_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]fileRow{}
	for rows.Next() {
		var batch string
		var row fileRow
		if err = rows.Scan(&batch, &row.name, &row.size, &row.storage, &row.status, &row.updatedMS); err != nil {
			return nil, err
		}
		if _, duplicate := out[batch]; duplicate {
			return nil, errors.New("multiple import files for one batch")
		}
		out[batch] = row
	}
	return out, rows.Err()
}

type candidate struct {
	batch, path, reason string
	size                int64
}

type report struct {
	Status         string   `json:"status"`
	Root           string   `json:"root"`
	OlderThanHours float64  `json:"olderThanHours"`
	Files          int      `json:"files"`
	Referenced     int      `json:"referenced"`
	Candidates     int      `json:"candidates"`
	CandidateBytes int64    `json:"candidateBytes"`
	CandidateList  []string `json:"candidateBatches,omitempty"`
	Missing        []string `json:"missing,omitempty"`
	Skipped        []string `json:"skipped,omitempty"`
	Deleted        int      `json:"deleted,omitempty"`
	DeletedBytes   int64    `json:"deletedBytes,omitempty"`
	Note           string   `json:"note"`
}

func scanFiles(root string) (map[string]os.FileInfo, []string, error) {
	out := map[string]os.FileInfo{}
	var skipped []string
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil, nil
		}
		return nil, nil, err
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return nil, nil, err
		}
		if entry.IsDir() || !batchPattern.MatchString(entry.Name()) || !info.Mode().IsRegular() {
			skipped = append(skipped, "ignored: "+entry.Name())
			continue
		}
		out[entry.Name()] = info
	}
	return out, skipped, nil
}

func run(st store, root string, olderThan time.Duration, now time.Time, apply bool, in io.Reader, out io.Writer) error {
	if olderThan < 0 || olderThan > 365*24*time.Hour {
		return errors.New("宽限期必须在 0 到 365 天之间")
	}
	rootInfo, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("无法读取原件目录: %w", err)
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("原件目录不是普通目录或为符号链接")
	}
	rows, err := st.Files()
	if err != nil {
		return fmt.Errorf("无法读取导入文件记录: %w", err)
	}
	files, skipped, err := scanFiles(root)
	if err != nil {
		return fmt.Errorf("扫描原件失败: %w", err)
	}
	cutoff := now.Add(-olderThan)
	r := report{Root: root, OlderThanHours: olderThan.Hours(), Files: len(files), Skipped: skipped,
		Note: "默认只报告；-apply 需输入确认语后才删除。仅删除 cancelled/committed 且超过宽限期的批次原件或未被引用的文件；staged/failed 保留。"}
	candidates := []candidate{}
	for batch, info := range files {
		row, found := rows[batch]
		if !found || row.storage != "originals/"+batch || row.size != info.Size() {
			if !info.ModTime().After(cutoff) {
				candidates = append(candidates, candidate{batch: batch, path: filepath.Join(root, batch), size: info.Size(), reason: "未引用或记录不匹配"})
			}
			continue
		}
		r.Referenced++
		if row.status != "cancelled" && row.status != "committed" {
			continue
		}
		latest := info.ModTime()
		if row.updatedMS > 0 {
			if t := time.UnixMilli(row.updatedMS); t.After(latest) {
				latest = t
			}
		}
		if !latest.After(cutoff) {
			candidates = append(candidates, candidate{batch: batch, path: filepath.Join(root, batch), size: info.Size(), reason: "批次 " + row.status + " 超过宽限期"})
		}
	}
	for batch, row := range rows {
		if _, found := files[batch]; !found && row.storage == "originals/"+batch {
			r.Missing = append(r.Missing, batch)
		}
	}
	sort.Strings(r.Missing)
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].batch < candidates[j].batch })
	r.Candidates = len(candidates)
	for _, item := range candidates {
		r.CandidateBytes += item.size
		if len(r.CandidateList) < 200 {
			r.CandidateList = append(r.CandidateList, item.batch+" ("+item.reason+")")
		}
	}
	r.Status = "reported"
	fmt.Fprintf(out, "原件目录：%s\n", root)
	fmt.Fprintf(out, "文件 %d 个；记录匹配 %d 个；候删除 %d 个（%d 字节，宽限 %.1f 小时）\n", r.Files, r.Referenced, r.Candidates, r.CandidateBytes, olderThan.Hours())
	if len(r.Missing) > 0 {
		fmt.Fprintf(out, "警告：%d 个记录声称保留但文件缺失（不会修复）：%s\n", len(r.Missing), strings.Join(r.Missing, ", "))
	}
	for _, note := range skipped {
		fmt.Fprintf(out, "已跳过：%s\n", note)
	}
	if !apply {
		fmt.Fprintln(out, "预览模式：未删除任何文件。要真正删除请重新运行并加 -apply。")
		return emit(out, r)
	}
	if len(candidates) == 0 {
		r.Status = "nothing-to-delete"
		fmt.Fprintln(out, "没有可删除的候选文件。")
		return emit(out, r)
	}
	confirmation := fmt.Sprintf("DELETE ORIGINALS %d", len(candidates))
	fmt.Fprintf(out, "确认已核对以上候选，请输入 %s：\n", confirmation)
	line, readErr := bufio.NewReader(io.LimitReader(in, 1024)).ReadString(byte(10))
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return readErr
	}
	if strings.TrimSpace(line) != confirmation {
		return errors.New("确认不匹配，未删除任何文件")
	}
	latestRows, err := st.Files()
	if err != nil {
		return fmt.Errorf("删除前重新检查记录失败，未删除: %w", err)
	}
	for _, item := range candidates {
		if row, found := latestRows[item.batch]; found && row.storage == "originals/"+item.batch && row.status != "cancelled" && row.status != "committed" {
			fmt.Fprintf(out, "跳过状态已变化的批次：%s\n", item.batch)
			continue
		}
		info, err := os.Lstat(item.path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != item.size {
			fmt.Fprintf(out, "跳过已变化的文件：%s\n", item.batch)
			continue
		}
		if err = os.Remove(item.path); err != nil {
			return fmt.Errorf("删除 %s 失败: %w", item.batch, err)
		}
		r.Deleted++
		r.DeletedBytes += item.size
	}
	r.Status = "applied"
	fmt.Fprintf(out, "已删除 %d 个原件，%d 字节；数据库记录未删除。\n", r.Deleted, r.DeletedBytes)
	return emit(out, r)
}

func emit(out io.Writer, r report) error {
	encoded, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}
	fmt.Fprintln(out, string(encoded))
	return nil
}

// Run 执行原件清理，args 为旧 `importctl` 工具的 os.Args[1:]。
// 退出码：0 成功、1 运行失败、2 用法/环境错误。
func Run(args []string) int {
	f := flag.NewFlagSet("importctl", flag.ContinueOnError)
	olderThan := f.Duration("older-than", 30*24*time.Hour, "只删除早于该宽限期的已取消/已提交批次原件")
	apply := f.Bool("apply", false, "确认后真正删除（默认只报告）")
	dataDir := f.String("data", "", "数据目录（默认 MINISCADA_DATA 或 data）")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if f.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "不接受位置参数")
		return 2
	}
	dir := *dataDir
	if dir == "" {
		dir = os.Getenv("MINISCADA_DATA")
	}
	if dir == "" {
		dir = "data"
	}
	dbPath := filepath.Join(dir, "config.db")
	if _, err := os.Stat(dbPath); err != nil {
		fmt.Fprintln(os.Stderr, "找不到配置数据库，请停止应用并使用一致副本或 -data 指定目录")
		return 2
	}
	db, err := sql.Open("sqlite", dbPath+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		fmt.Fprintln(os.Stderr, "无法以只读方式打开数据库")
		return 1
	}
	defer db.Close()
	root := filepath.Join(dir, "import-originals")
	if err = run(sqliteStore{db: db}, root, *olderThan, time.Now().UTC(), *apply, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
