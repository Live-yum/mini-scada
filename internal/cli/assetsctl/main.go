// assetsctl reports and optionally removes unreferenced content-addressed image
// files. It is dry-run by default: only an explicit -apply plus typed
// confirmation deletes anything, and a hash still referenced by any screen
// version is never removed even if its database row is missing.
package assetsctl

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mini-scada/internal/scada"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"mini-scada/internal/assets/lifecycle"
)

// assetLifecycleLockWait bounds how long -apply waits for the shared asset
// lifecycle lock before refusing to delete anything. A variable so tests can
// shorten it.
var assetLifecycleLockWait = 30 * time.Second

var (
	dirPattern  = regexp.MustCompile(`^[0-9a-f]{2}$`)
	filePattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// store is the read-only database view assetsctl needs. Tests provide a fake.
type store interface {
	// Assets returns hash -> created_ms for every registered asset.
	Assets() (map[string]int64, error)
	// Referenced returns every hash referenced by any screen version.
	Referenced() (map[string]bool, error)
}

type sqliteStore struct {
	db      *sql.DB
	dataDir string
}

// stagedBatchGuard lets assetsctl defer cleanup while an import is staging.
// The test fake does not need to implement it.
type stagedBatchGuard interface {
	ActiveStaged() (bool, error)
}

func (s sqliteStore) ActiveStaged() (bool, error) {
	var count int
	if e := s.db.QueryRow(`SELECT count(*) FROM import_batches WHERE status='staged'`).Scan(&count); e != nil {
		return false, e
	}
	return count > 0, nil
}

func (s sqliteStore) Assets() (map[string]int64, error) {
	rows, e := s.db.Query(`SELECT sha256,created_ms FROM assets`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var hash string
		var created int64
		if e = rows.Scan(&hash, &created); e != nil {
			return nil, e
		}
		out[hash] = created
	}
	return out, rows.Err()
}

func (s sqliteStore) Referenced() (map[string]bool, error) {
	rows, e := s.db.Query(`SELECT DISTINCT asset_hash FROM version_assets`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var hash string
		if e = rows.Scan(&hash); e != nil {
			return nil, e
		}
		out[hash] = true
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	if e = s.addActiveStagedRefs(out); e != nil {
		return nil, e
	}
	return out, nil
}

var assetsctlStageID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// addActiveStagedRefs protects assets used only by an active staged import.
// The stage step stores canonical assets before a screen is committed, so
// version_assets is not sufficient for a safe manual cleanup.
func (s sqliteStore) addActiveStagedRefs(out map[string]bool) error {
	rows, e := s.db.Query(`SELECT f.batch_id,s.id FROM import_screens s JOIN import_files f ON f.id=s.file_id JOIN import_batches b ON b.id=f.batch_id WHERE b.status='staged' AND s.status='staged'`)
	if e != nil {
		return e
	}
	defer rows.Close()
	type staged struct{ batch, screen string }
	items := make([]staged, 0)
	for rows.Next() {
		var item staged
		if e = rows.Scan(&item.batch, &item.screen); e != nil {
			return e
		}
		if !assetsctlStageID.MatchString(item.batch) || !assetsctlStageID.MatchString(item.screen) {
			return errors.New("invalid staged screen identifier")
		}
		items = append(items, item)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	for _, item := range items {
		path := filepath.Join(s.dataDir, "staging", "imports", item.batch+"-"+item.screen+".json")
		info, e := os.Lstat(path)
		if e != nil {
			return fmt.Errorf("读取暂存画面失败: %w", e)
		}
		if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > scada.MaxSceneBytes {
			return errors.New("暂存画面文件无效")
		}
		raw, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		var scene struct {
			Assets []struct {
				Hash string `json:"hash"`
			} `json:"assets"`
		}
		if e = json.Unmarshal(raw, &scene); e != nil {
			return fmt.Errorf("暂存画面 JSON 无效: %w", e)
		}
		for _, asset := range scene.Assets {
			if !filePattern.MatchString(asset.Hash) {
				return errors.New("暂存画面包含无效资源哈希")
			}
			out[asset.Hash] = true
		}
	}
	return nil
}

type assetFile struct {
	hash    string
	dir     string
	size    int64
	modTime time.Time
}

// scanAssets walks only the content-addressed layout (<2 hex>/<64 hex>) as
// regular non-symlink files. Anything else is reported and left untouched.
func scanAssets(root string) (map[string]assetFile, []string, error) {
	out := map[string]assetFile{}
	var skipped []string
	entries, e := os.ReadDir(root)
	if e != nil {
		return nil, nil, e
	}
	for _, entry := range entries {
		// Dot-prefixed entries are infrastructure (the shared lifecycle lock,
		// the quota write lock, atomic pending files), not assets or anomalies.
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if !entry.IsDir() || !dirPattern.MatchString(entry.Name()) {
			skipped = append(skipped, "unexpected entry: "+entry.Name())
			continue
		}
		dir := filepath.Join(root, entry.Name())
		files, e := os.ReadDir(dir)
		if e != nil {
			return nil, nil, e
		}
		for _, file := range files {
			if strings.HasPrefix(file.Name(), ".") {
				continue
			}
			if file.IsDir() || !filePattern.MatchString(file.Name()) {
				skipped = append(skipped, "ignored file: "+entry.Name()+"/"+file.Name())
				continue
			}
			info, e := file.Info()
			if e != nil {
				return nil, nil, e
			}
			if !info.Mode().IsRegular() {
				skipped = append(skipped, "ignored non-regular: "+entry.Name()+"/"+file.Name())
				continue
			}
			if !strings.HasPrefix(file.Name(), entry.Name()) {
				skipped = append(skipped, "misfiled asset: "+entry.Name()+"/"+file.Name())
				continue
			}
			out[file.Name()] = assetFile{hash: file.Name(), dir: dir, size: info.Size(), modTime: info.ModTime()}
		}
	}
	return out, skipped, nil
}

type report struct {
	Status            string   `json:"status"`
	Root              string   `json:"root"`
	OlderThanHours    float64  `json:"olderThanHours"`
	Files             int      `json:"files"`
	Referenced        int      `json:"referenced"`
	Candidates        int      `json:"candidates"`
	CandidateBytes    int64    `json:"candidateBytes"`
	CandidateHashes   []string `json:"candidateHashes,omitempty"`
	MissingReferenced []string `json:"missingReferenced,omitempty"`
	Skipped           []string `json:"skipped,omitempty"`
	Deleted           int      `json:"deleted,omitempty"`
	DeletedBytes      int64    `json:"deletedBytes,omitempty"`
	Note              string   `json:"note"`
}

// run performs the scan and, when apply is true, deletes candidates after the
// typed confirmation matches. It never deletes a referenced hash.
func run(st store, root string, olderThan time.Duration, now time.Time, apply bool, in io.Reader, out io.Writer) error {
	if olderThan < 0 || olderThan > 365*24*time.Hour {
		return errors.New("宽限期必须在 0 到 365 天之间")
	}
	rootInfo, e := os.Lstat(root)
	if e != nil {
		return fmt.Errorf("无法读取资源目录: %w", e)
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("资源目录不是普通目录或为符号链接")
	}
	assets, e := st.Assets()
	if e != nil {
		return fmt.Errorf("无法读取 assets 表: %w", e)
	}
	referenced, e := st.Referenced()
	if e != nil {
		return fmt.Errorf("无法读取 version_assets 表: %w", e)
	}
	files, skipped, e := scanAssets(root)
	if e != nil {
		return fmt.Errorf("扫描资源文件失败: %w", e)
	}
	cutoff := now.Add(-olderThan)
	r := report{Root: root, OlderThanHours: olderThan.Hours(), Files: len(files), Skipped: skipped,
		Note: "默认只报告；-apply 需输入确认语后才删除。被任何画面版本引用的资源永不删除。"}
	candidates := []assetFile{}
	for hash, file := range files {
		if referenced[hash] {
			r.Referenced++
			continue
		}
		// Age is the later of the file time and the registration time so a
		// just-registered asset can never be treated as old by clock skew.
		created := file.modTime
		if ms, ok := assets[hash]; ok && ms > 0 {
			if t := time.UnixMilli(ms); t.After(created) {
				created = t
			}
		}
		if created.After(cutoff) {
			continue
		}
		candidates = append(candidates, file)
	}
	for hash := range referenced {
		if _, ok := files[hash]; !ok {
			r.MissingReferenced = append(r.MissingReferenced, hash)
		}
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].hash < candidates[j].hash })
	sort.Strings(r.MissingReferenced)
	r.Candidates = len(candidates)
	for _, candidate := range candidates {
		r.CandidateBytes += candidate.size
		if len(r.CandidateHashes) < 200 {
			r.CandidateHashes = append(r.CandidateHashes, candidate.hash)
		}
	}
	r.Status = "reported"
	fmt.Fprintf(out, "资源目录：%s\n", root)
	fmt.Fprintf(out, "文件 %d 个；被引用 %d 个；候删除 %d 个（%d 字节，宽限 %.1f 小时）\n", r.Files, r.Referenced, r.Candidates, r.CandidateBytes, olderThan.Hours())
	if len(r.MissingReferenced) > 0 {
		fmt.Fprintf(out, "警告：%d 个被引用资源文件缺失（不会自动修复）：%s\n", len(r.MissingReferenced), strings.Join(r.MissingReferenced, ", "))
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
	if guard, ok := st.(stagedBatchGuard); ok {
		active, e := guard.ActiveStaged()
		if e != nil {
			return fmt.Errorf("检查活跃暂存批次失败，未删除: %w", e)
		}
		if active {
			r.Status = "deferred"
			r.Note = "存在活跃暂存导入批次，已暂缓删除；请等待暂存/提交完成或取消后重试。"
			fmt.Fprintln(out, "存在活跃暂存导入批次，已暂缓删除。")
			return emit(out, r)
		}
	}
	confirmation := fmt.Sprintf("DELETE ORPHANS %d", len(candidates))
	fmt.Fprintf(out, "确认已备份并核对以上候选与缺失引用后，请输入 %s：\n", confirmation)
	line, err := bufio.NewReader(io.LimitReader(in, 1024)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if strings.TrimSpace(line) != confirmation {
		return errors.New("确认不匹配，未删除任何文件")
	}
	// The final reference re-check and the deletions must be mutually exclusive
	// with reference writers (screen version commits, duplicate/restore and
	// staged import commits) and with the online GC. All preparation above is
	// read-only and lock-free; take the shared cross-process asset lifecycle
	// lock now and only ever delete while holding it.
	lockCtx, cancel := context.WithTimeout(context.Background(), assetLifecycleLockWait)
	lock, e := lifecycle.Acquire(lockCtx, root)
	cancel()
	if e != nil {
		return fmt.Errorf("无法获取素材生命周期锁，未删除任何文件: %w", e)
	}
	defer func() {
		if releaseErr := lock.Release(); releaseErr != nil {
			fmt.Fprintf(os.Stderr, "警告：释放素材生命周期锁失败: %v\n", releaseErr)
		}
	}()
	// Re-check references immediately before deleting: a concurrent version
	// commit must not lose its asset.
	referenced, e = st.Referenced()
	if e != nil {
		return fmt.Errorf("删除前重新检查引用失败，未删除: %w", e)
	}
	for _, candidate := range candidates {
		fresh, e := st.Referenced()
		if e != nil {
			return fmt.Errorf("删除前重新检查引用失败，未删除: %w", e)
		}
		if fresh[candidate.hash] {
			fmt.Fprintf(out, "跳过已变为引用的资源：%s\n", candidate.hash)
			continue
		}
		path := filepath.Join(candidate.dir, candidate.hash)
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Size() != candidate.size {
			fmt.Fprintf(out, "跳过已变化的文件：%s\n", candidate.hash)
			continue
		}
		if e = os.Remove(path); e != nil {
			return fmt.Errorf("删除 %s 失败: %w", candidate.hash, e)
		}
		r.Deleted++
		r.DeletedBytes += candidate.size
	}
	r.Status = "applied"
	fmt.Fprintf(out, "已删除 %d 个文件，%d 字节。数据库中的 assets 行未删除；如需清理请另行核对外键引用。\n", r.Deleted, r.DeletedBytes)
	return emit(out, r)
}

func emit(out io.Writer, r report) error {
	encoded, e := json.MarshalIndent(r, "", " ")
	if e != nil {
		return e
	}
	fmt.Fprintln(out, string(encoded))
	return nil
}

// Run 执行孤儿资源扫描/回收，args 为旧 `assetsctl` 工具的 os.Args[1:]。
// 退出码：0 成功、1 运行失败、2 用法/环境错误。
func Run(args []string) int {
	f := flag.NewFlagSet("assetsctl", flag.ContinueOnError)
	olderThan := f.Duration("older-than", 24*time.Hour, "只删除早于该宽限期的未引用资源")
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
	if _, e := os.Stat(dbPath); e != nil {
		fmt.Fprintln(os.Stderr, "找不到配置数据库，请停止应用并使用一致副本或 -data 指定目录")
		return 2
	}
	db, e := sql.Open("sqlite", dbPath+"?mode=ro&_pragma=busy_timeout(5000)")
	if e != nil {
		fmt.Fprintln(os.Stderr, "无法以只读方式打开数据库")
		return 1
	}
	defer db.Close()
	root := filepath.Join(dir, "assets")
	if e = run(sqliteStore{db: db, dataDir: dir}, root, *olderThan, time.Now().UTC(), *apply, os.Stdin, os.Stdout); e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 1
	}
	return 0
}
