// HTTP JSON 驱动传输层复用（方案 §10.3 HTTP 行）。
//
// 改造前每次 fetch 都新建 http.Transport 并设置 DisableKeepAlives=true、
// defer CloseIdleConnections()，同一连接配置的多个点位每次采集都要重新做
// TCP/TLS 握手。本文件按“影响 Transport 行为的配置”缓存并复用
// http.Client/Transport：缓存有界（最多 clientCacheMaxEntries 个 key），
// 最久未用的条目在插入新条目时淘汰并关闭其空闲连接。
//
// 安全边界必须与改造前逐条一致（不得放宽）：
//   - DialContext 在每条新 TCP 连接建立前解析 DNS 并逐地址校验 AllowedCIDRs；
//     连接池只能复用已经过该校验的连接，不缓存地址校验结果；
//   - Proxy=nil：环境变量代理继续被忽略；
//   - DisableCompression=true，且响应 Content-Encoding 仍被 Read/fetch 拒绝；
//   - MaxResponseHeaderBytes 保持 32768；
//   - 配置了 CA PEM 时 TLSClientConfig 使用同一 CA bundle、MinVersion=TLS1.2；
//     未配置时使用操作系统根证书（TLSClientConfig=nil）；
//   - CheckRedirect 仍拒绝全部重定向。
//
// 缓存 key 只包含 Transport 相关配置（CA PEM + 归一化排序后的 CIDR 列表 +
// key 版本号）；URL、方法、请求头、超时、凭据都按请求生效、不影响 Transport，
// 因此不参与 key。
package httpjson

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"sync"
	"time"
)

const (
	// clientCacheMaxEntries 是缓存条目上限。每个条目持有自己的空闲连接池；
	// 16 覆盖实际部署中 CA/CIDR 配置的组合数，同时保证配置频繁变动时内存与
	// 空闲 socket 仍有界。
	clientCacheMaxEntries = 16
	// transportKeyVersion 混入每个缓存 key。修改 Transport 字段或拨号行为时
	// 必须递增，避免旧 client 在新语义下被复用。
	transportKeyVersion = "mini-scada/httpjson/transport/v2"
	// maxResponseHeaderBytes 是响应头大小上限（与改造前一致）。
	maxResponseHeaderBytes = 32768
	// maxIdleConns 按 Go 默认 Transport 的容量限制单个缓存条目下跨主机的空闲连接。
	// 自建 Transport 留零会取消总上限；逐主机的默认上限则保持不变。
	maxIdleConns = 100
	// idleConnTimeout 限制空闲连接的最长存活时间，只影响下一次何时重新握手，
	// 不改变逐连接 DNS/CIDR 校验。
	idleConnTimeout = 90 * time.Second
)

// cachedTransport 是一个缓存条目：共享的 http.Client 及其 Transport。
// 保存 transport 是为了在淘汰时关闭空闲连接。
type cachedTransport struct {
	client    *http.Client
	transport *http.Transport
	// lastUsed 是 LRU 时钟值，越大越新。
	lastUsed uint64
}

// transportClientCache 是 mutex + map 的有界 LRU 缓存。临界区内只做查表或
// 构造一个 Transport（最多 16 条存活条目），不会长时间持锁。
type transportClientCache struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]*cachedTransport
	clock   uint64
}

var defaultClientCache = &transportClientCache{entries: make(map[[sha256.Size]byte]*cachedTransport)}

// transportCacheKey 对所有影响 Transport 行为的配置做 SHA-256：CA PEM（空表示
// 操作系统根证书）、归一化并按字典序排序的 AllowedCIDR 列表、key 版本号。
// 不参与 key 的配置（URL、方法、请求头、超时、凭据）均按请求生效，不会改变
// Transport 行为。
func transportCacheKey(caPEM string, prefixes []netip.Prefix) [sha256.Size]byte {
	// 归一化并去重：CIDR 顺序不同或存在完全重复的配置语义相同，应命中同一条目。
	normalized := make([]string, 0, len(prefixes))
	seen := make(map[netip.Prefix]bool, len(prefixes))
	for _, raw := range prefixes {
		p := raw.Masked()
		if seen[p] {
			continue
		}
		seen[p] = true
		normalized = append(normalized, p.String())
	}
	sort.Strings(normalized)

	h := sha256.New()
	// 使用长度前缀编码，避免 CA PEM 与 CIDR 字符串拼接产生歧义。
	_, _ = fmt.Fprintf(h, "%s\x00ca:%d\x00", transportKeyVersion, len(caPEM))
	_, _ = h.Write([]byte(caPEM))
	for _, p := range normalized {
		_, _ = fmt.Fprintf(h, "\x00cidr:%d\x00%s", len(p), p)
	}
	var out [sha256.Size]byte
	copy(out[:], h.Sum(nil))
	return out
}

// get 返回 key 对应的缓存 client，未命中时用 build 构造。查找与构造在同一
// 临界区内完成，因此同一配置的并发首请求只会创建一个 Transport。插入后若
// 超过 clientCacheMaxEntries，则淘汰最久未用条目，并在解锁后关闭其空闲连接。
func (c *transportClientCache) get(key [sha256.Size]byte, build func() (*http.Transport, error)) (*http.Client, error) {
	c.mu.Lock()
	if entry, ok := c.entries[key]; ok {
		c.clock++
		entry.lastUsed = c.clock
		client := entry.client
		c.mu.Unlock()
		return client, nil
	}
	transport, err := build()
	if err != nil {
		c.mu.Unlock()
		return nil, err
	}
	client := &http.Client{
		Transport: transport,
		// 与改造前一致：任何重定向（含同源）都视为配置外行为直接拒绝。
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("redirects forbidden")
		},
	}
	c.clock++
	c.entries[key] = &cachedTransport{client: client, transport: transport, lastUsed: c.clock}
	evicted := c.evictOldestLocked()
	c.mu.Unlock()
	if evicted != nil {
		// 只关闭空闲连接；正在进行的请求不受影响。未淘汰的 Transport 不再
		// 每请求 CloseIdleConnections，这是连接复用的关键。
		evicted.transport.CloseIdleConnections()
	}
	return client, nil
}

// evictOldestLocked 在超出容量时删除最久未用条目并返回它；调用方必须持有 c.mu。
func (c *transportClientCache) evictOldestLocked() *cachedTransport {
	if len(c.entries) <= clientCacheMaxEntries {
		return nil
	}
	var oldestKey [sha256.Size]byte
	var oldest *cachedTransport
	for key, entry := range c.entries {
		if oldest == nil || entry.lastUsed < oldest.lastUsed {
			oldestKey, oldest = key, entry
		}
	}
	delete(c.entries, oldestKey)
	return oldest
}

// newTransport 构造保持原有安全语义的 Transport。DialContext 对每条新 TCP
// 连接（包括空闲连接超时/断开后的重连）重新解析 DNS 并校验 AllowedCIDRs，
// 因此连接池只可能复用已经通过策略校验的地址。prefixes 已由调用方归一化。
func newTransport(prefixes []netip.Prefix, caPEM string) (*http.Transport, error) {
	// 复制一份，避免未来调用方修改切片后影响共享 Transport 的拨号行为。
	checked := make([]netip.Prefix, len(prefixes))
	copy(checked, prefixes)
	dialer := &net.Dialer{}
	transport := &http.Transport{
		// 显式忽略环境变量代理：不允许把已校验的请求转发给代理。
		Proxy:                  nil,
		DisableKeepAlives:      false,
		DisableCompression:     true,
		MaxResponseHeaderBytes: maxResponseHeaderBytes,
		MaxIdleConns:           maxIdleConns,
		IdleConnTimeout:        idleConnTimeout,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			// 每条新 TCP 连接都重新解析并校验，绕不过 AllowCIDRs。
			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			var last error
			for _, ip := range ips {
				ip = ip.Unmap()
				allowed := false
				for _, p := range checked {
					if p.Contains(ip) {
						allowed = true
						break
					}
				}
				if !allowed {
					continue
				}
				conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				last = err
			}
			if last != nil {
				return nil, last
			}
			return nil, errors.New("resolved address outside allowed CIDRs")
		},
	}
	if pool, err := caPool(caPEM); err != nil {
		transport.CloseIdleConnections()
		return nil, err
	} else if pool != nil {
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return transport, nil
}

// cachedClientFor 从缓存取回（或创建）该 Options 对应的共享 client。
// 调用方必须已经通过 ValidateOptions；这里仍会重新解析 CIDR 并防御性报错，
// 绝不静默跳过某个网段（跳过只会放宽访问）。
func cachedClientFor(o Options) (*http.Client, error) {
	prefixes, err := parseAllowedPrefixes(o.AllowedCIDRs)
	if err != nil {
		return nil, err
	}
	key := transportCacheKey(o.CAPEM, prefixes)
	return defaultClientCache.get(key, func() (*http.Transport, error) {
		return newTransport(prefixes, o.CAPEM)
	})
}

// parseAllowedPrefixes 把配置的 CIDR 归一化为 masked prefix。Options 通常已
// 校验过；这里重复校验是为了让任何调用路径都不会静默放宽允许范围。
func parseAllowedPrefixes(raw []string) ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(raw))
	for _, value := range raw {
		p, err := netip.ParsePrefix(value)
		if err != nil || p.Addr().Is4In6() {
			return nil, errors.New("invalid allowed CIDR")
		}
		prefixes = append(prefixes, p.Masked())
	}
	return prefixes, nil
}

// resetClientCache 清空缓存并关闭所有空闲连接。仅供测试使用（包内、不导出），
// 生产路径不会清空缓存。
func resetClientCache() {
	defaultClientCache.mu.Lock()
	stale := defaultClientCache.entries
	defaultClientCache.entries = make(map[[sha256.Size]byte]*cachedTransport)
	defaultClientCache.clock = 0
	defaultClientCache.mu.Unlock()
	for _, entry := range stale {
		entry.transport.CloseIdleConnections()
	}
}

// clientCacheSize 返回当前缓存条目数，供测试断言缓存有界；生产路径不读取。
func clientCacheSize() int {
	defaultClientCache.mu.Lock()
	defer defaultClientCache.mu.Unlock()
	return len(defaultClientCache.entries)
}
