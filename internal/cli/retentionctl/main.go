// retentionctl previews and explicitly applies one fixed IoTDB TTL rule.
package retentionctl

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/apache/iotdb-client-go/v2/client"
)

const path = "root.miniscada.**"
const dayMS int64 = 24 * 60 * 60 * 1000

type rule struct {
	Path string
	TTL  string
}

type database interface {
	Rules() ([]rule, error)
	Apply(int64) error
}

type iotdb struct{ session *client.Session }

func (d iotdb) Rules() ([]rule, error) {
	timeout := int64(5000)
	ds, err := d.session.ExecuteQueryStatement("SHOW ALL TTL", &timeout)
	if err != nil {
		return nil, err
	}
	defer ds.Close()
	var rules []rule
	for {
		more, err := ds.Next()
		if err != nil {
			return nil, err
		}
		if !more {
			break
		}
		p, err := ds.GetString("Device")
		if err != nil {
			return nil, err
		}
		ttl, err := ds.GetString("TTL(ms)")
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule{p, ttl})
		if len(rules) > 1000 {
			return nil, errors.New("too many TTL rules")
		}
	}
	return rules, nil
}

func (d iotdb) Apply(ttl int64) error {
	return d.session.ExecuteNonQueryStatement(fmt.Sprintf("SET TTL TO %s %d", path, ttl))
}

func run(db database, days int, apply bool, in io.Reader, out io.Writer, now time.Time) error {
	if days < 1 || days > 36500 {
		return errors.New("保留天数必须在 1 至 36500 之间")
	}
	rules, err := db.Rules()
	if err != nil {
		return fmt.Errorf("无法读取现有 TTL，未执行更改: %w", err)
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].Path < rules[j].Path })
	fmt.Fprintln(out, "当前全部 TTL 规则（毫秒；极大值表示无限）：")
	if len(rules) == 0 {
		fmt.Fprintln(out, "（无显式规则）")
	}
	for _, r := range rules {
		fmt.Fprintf(out, "%s  %s\n", r.Path, r.TTL)
	}
	ttl := int64(days) * dayMS
	fmt.Fprintf(out, "计划：%s 设置为 %d 天（%d 毫秒）；按当前 UTC 时间，约早于 %s 的数据将过期。\n", path, days, ttl, now.UTC().Add(-time.Duration(days)*24*time.Hour).Format(time.RFC3339))
	fmt.Fprintln(out, "缩短期限可能不可逆地删除历史数据；影响记录数量未知。父级和更具体的规则可能影响实际结果，请人工检查全部规则。补传队列不会被删除。")
	if !apply {
		fmt.Fprintln(out, "预览模式：未修改数据库。要执行请重新运行并加 -apply。")
		return nil
	}
	confirmation := fmt.Sprintf("APPLY %s %d", path, days)
	fmt.Fprintf(out, "确认已核对地址、全部规则和影响后，请输入 %s：\n", confirmation)
	line, err := bufio.NewReader(io.LimitReader(in, 1024)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if strings.TrimSpace(line) != confirmation {
		return errors.New("确认不匹配，未执行更改")
	}
	current, err := db.Rules()
	if err != nil {
		return fmt.Errorf("无法重新检查 TTL，未执行更改: %w", err)
	}
	sort.Slice(current, func(i, j int) bool { return current[i].Path < current[j].Path })
	if !slices.Equal(rules, current) {
		return errors.New("TTL 规则自预览后已变化，未执行更改，请重新预览")
	}
	if err = db.Apply(ttl); err != nil {
		return fmt.Errorf("TTL 设置失败或结果未知，请重新检查实际规则: %w", err)
	}
	after, err := db.Rules()
	if err != nil {
		return fmt.Errorf("设置已提交，但重新读取失败，请人工核实: %w", err)
	}
	for _, r := range after {
		if r.Path == path && r.TTL == strconv.FormatInt(ttl, 10) {
			fmt.Fprintln(out, "已读取到目标规则；其他规则及实际生效范围仍需人工核实。")
			return nil
		}
	}
	return errors.New("设置已提交，但未读取到目标规则，请人工核实")
}

// Run 执行 TTL 预览/应用，args 为旧 `retentionctl` 工具的 os.Args[1:]。
// 退出码：0 成功、1 运行失败、2 用法/配置错误。
func Run(args []string) int {
	f := flag.NewFlagSet("retentionctl", flag.ContinueOnError)
	days := f.Int("days", 365, "保留天数（默认 365）")
	apply := f.Bool("apply", false, "交互确认后修改 TTL")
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
	host, port, user, pass := os.Getenv("MINISCADA_IOTDB_HOST"), os.Getenv("MINISCADA_IOTDB_PORT"), os.Getenv("MINISCADA_IOTDB_USER"), os.Getenv("MINISCADA_IOTDB_PASSWORD")
	if port == "" {
		port = "6667"
	}
	portNumber, err := strconv.Atoi(port)
	if host == "" || user == "" || pass == "" || err != nil || portNumber < 1 || portNumber > 65535 || *days < 1 || *days > 36500 {
		fmt.Fprintln(os.Stderr, "请配置 IoTDB 地址、端口、用户名、密码和有效保留天数")
		return 2
	}
	fmt.Fprintf(os.Stdout, "IoTDB 地址：%s:%s；用户：%s\n", host, port, user)
	pool := client.NewSessionPool(&client.PoolConfig{Host: host, Port: port, UserName: user, Password: pass, TimeZone: "UTC"}, 1, 5000, 5000, false)
	defer pool.Close()
	session, err := pool.GetSession()
	if err != nil {
		fmt.Fprintln(os.Stderr, "连接 IoTDB 失败")
		return 1
	}
	defer pool.PutBack(session)
	if err = run(iotdb{&session}, *days, *apply, os.Stdin, os.Stdout, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
