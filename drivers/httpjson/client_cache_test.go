package httpjson

// Phase 5 协议连接复用（方案 §10.3 HTTP 行）回归测试。
//
// 覆盖点：
//  1. 同一连接配置连续采集复用 keep-alive 连接（httptest ConnState 统计真实
//     TCP 连接数，1 条而不是每次 fetch 一条）；
//  2. 缓存 key：AllowedCIDR 排序/去重归一化、CIDR 集合不同、CA PEM 不同；
//  3. 淘汰：超过上限淘汰最久未用条目并关闭其空闲连接，缓存不无限增长；
//  4. 安全语义不回退：重定向仍拒绝、AllowCIDRs 外地址仍拒绝（逐连接校验）、
//     Transport 的 Proxy/压缩/头大小/TLS/CheckRedirect 配置与改造前一致。

import (
	"context"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// connCounter 统计 httptest 服务器真实接受/关闭的 TCP 连接数。StateNew 即一轮
// 新建连接（含 TCP 与 TLS 握手），keep-alive 复用不会再次触发。
type connCounter struct {
	opened atomic.Int32
	closed atomic.Int32
}

func countConnStates(counter *connCounter) func(net.Conn, http.ConnState) {
	return func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateNew:
			counter.opened.Add(1)
		case http.StateClosed, http.StateHijacked:
			counter.closed.Add(1)
		}
	}
}

// newCountingServer 启动一个统计连接数的 httptest 明文服务器；测试结束先清空
// 客户端缓存（关闭空闲连接）再关闭服务器。
func newCountingServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *connCounter) {
	t.Helper()
	counter := &connCounter{}
	srv := httptest.NewUnstartedServer(handler)
	srv.Config.ConnState = countConnStates(counter)
	srv.Start()
	t.Cleanup(func() {
		resetClientCache()
		srv.Close()
	})
	return srv, counter
}

// newCountingTLSServer 同上，但使用 httptest 自签证书的 TLS 服务器。
func newCountingTLSServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *connCounter) {
	t.Helper()
	counter := &connCounter{}
	srv := httptest.NewUnstartedServer(handler)
	srv.Config.ConnState = countConnStates(counter)
	srv.StartTLS()
	t.Cleanup(func() {
		resetClientCache()
		srv.Close()
	})
	return srv, counter
}

// cacheTestOptions 构造一个明文测试配置：显式 allowInsecure + loopback CIDR。
func cacheTestOptions(rawURL string, cidrs ...string) Options {
	if len(cidrs) == 0 {
		cidrs = []string{"127.0.0.1/32"}
	}
	return Options{URL: rawURL, TimeoutMS: 1000, AllowedCIDRs: cidrs, AllowInsecure: true}
}

// readInt 执行一次 Read 并断言 int32 值。
func readInt(t *testing.T, o Options, jsonPath string, want int32) {
	t.Helper()
	sample, err := Read(context.Background(), o, Source{JSONPath: jsonPath}, "int32")
	if err != nil {
		t.Fatalf("Read(%s, %s): %v", o.URL, jsonPath, err)
	}
	if sample.Value != want {
		t.Fatalf("Read(%s, %s) = %v, want %v", o.URL, jsonPath, sample.Value, want)
	}
}

// TestClientCacheReusesKeepAliveConnection 是改造的核心验收：同一连接配置连续
// 采集（模拟同一 URL 的多个点位）只建立 1 条 TCP 连接。改造前每次 fetch 都
// DisableKeepAlives=true 且 defer CloseIdleConnections，必然每次一条新连接。
func TestClientCacheReusesKeepAliveConnection(t *testing.T) {
	resetClientCache()
	var requests atomic.Int32
	srv, counter := newCountingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"a":1,"b":2,"c":3}`))
	})
	o := cacheTestOptions(srv.URL)
	readInt(t, o, "a", 1)
	readInt(t, o, "b", 2)
	readInt(t, o, "c", 3)
	if got := requests.Load(); got != 3 {
		t.Fatalf("server saw %d requests, want 3", got)
	}
	if got := counter.opened.Load(); got != 1 {
		t.Fatalf("same transport config opened %d TCP connections, want 1 (keep-alive reuse)", got)
	}
	if got := clientCacheSize(); got != 1 {
		t.Fatalf("cache size = %d, want 1", got)
	}
}

// TestClientCacheKeyNormalization 验证缓存 key 对 AllowedCIDRs 做排序+去重：
// 语义相同的配置命中同一 client，CIDR 集合不同则不复用。
func TestClientCacheKeyNormalization(t *testing.T) {
	resetClientCache()
	defer resetClientCache()

	first := Options{AllowedCIDRs: []string{"127.0.0.1/32", "10.0.0.0/8"}}
	second := Options{AllowedCIDRs: []string{"10.0.0.0/8", "127.0.0.1/32", "127.0.0.1/32"}}
	clientA, err := cachedClientFor(first)
	if err != nil {
		t.Fatalf("cachedClientFor(first): %v", err)
	}
	clientB, err := cachedClientFor(second)
	if err != nil {
		t.Fatalf("cachedClientFor(second): %v", err)
	}
	if clientA != clientB {
		t.Fatal("CIDR order/duplicates produced different cached clients")
	}
	if got := clientCacheSize(); got != 1 {
		t.Fatalf("cache size = %d, want 1 after normalized key", got)
	}

	third := Options{AllowedCIDRs: []string{"127.0.0.1/32"}}
	clientC, err := cachedClientFor(third)
	if err != nil {
		t.Fatalf("cachedClientFor(third): %v", err)
	}
	if clientC == clientA {
		t.Fatal("different CIDR sets shared a cached client")
	}
	if got := clientCacheSize(); got != 2 {
		t.Fatalf("cache size = %d, want 2", got)
	}
}

// TestCachedTransportSecurityConfig 直接锁定 Transport 的安全相关配置，防止后续
// 重构悄悄放宽：Proxy=nil、keep-alive 开启、压缩关闭、响应头上限、逐连接
// DialContext、拒绝全部重定向、TLS 使用配置的 CA 且 MinVersion=TLS1.2。
func TestCachedTransportSecurityConfig(t *testing.T) {
	resetClientCache()
	defer resetClientCache()

	plain, err := cachedClientFor(Options{AllowedCIDRs: []string{"127.0.0.1/32"}})
	if err != nil {
		t.Fatalf("cachedClientFor(plain): %v", err)
	}
	transport, ok := plain.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("cached client transport type = %T, want *http.Transport", plain.Transport)
	}
	if transport.Proxy != nil {
		t.Fatal("Proxy must stay nil (environment proxies ignored)")
	}
	if transport.DisableKeepAlives {
		t.Fatal("DisableKeepAlives must stay false for connection reuse")
	}
	if !transport.DisableCompression {
		t.Fatal("DisableCompression must stay true")
	}
	if transport.MaxResponseHeaderBytes != 32768 {
		t.Fatalf("MaxResponseHeaderBytes = %d, want 32768", transport.MaxResponseHeaderBytes)
	}
	if transport.MaxIdleConns != 100 {
		t.Fatalf("MaxIdleConns = %d, want 100 across all hosts", transport.MaxIdleConns)
	}
	if transport.DialContext == nil {
		t.Fatal("DialContext must exist to enforce DNS/CIDR checks per connection")
	}
	if transport.TLSClientConfig != nil {
		t.Fatal("no CA PEM must keep TLSClientConfig nil (OS roots)")
	}
	if plain.CheckRedirect == nil {
		t.Fatal("CheckRedirect must be installed")
	}
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := plain.CheckRedirect(req, nil); err == nil {
		t.Fatal("cached client accepted a redirect")
	}

	// 配置 CA PEM 后：RootCAs 来自同一 bundle，MinVersion 不低于 TLS1.2。
	tlsSrv, _ := newCountingTLSServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"v":1}`))
	})
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsSrv.Certificate().Raw})
	secure, err := cachedClientFor(Options{AllowedCIDRs: []string{"127.0.0.1/32"}, CAPEM: string(ca)})
	if err != nil {
		t.Fatalf("cachedClientFor(CA): %v", err)
	}
	secureTransport, ok := secure.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("secure client transport type = %T", secure.Transport)
	}
	if secureTransport.TLSClientConfig == nil {
		t.Fatal("CA PEM must produce a TLSClientConfig")
	}
	if secureTransport.TLSClientConfig.RootCAs == nil {
		t.Fatal("TLSClientConfig.RootCAs must use the configured CA bundle")
	}
	if secureTransport.TLSClientConfig.MinVersion < 0x0303 {
		t.Fatalf("TLS MinVersion = %#x, want >= TLS1.2 (0x0303)", secureTransport.TLSClientConfig.MinVersion)
	}
}

// TestClientCacheDifferentCIDRKeysDoNotShareConnections 验证 AllowedCIDR 集合不同
// 的配置各自持有连接池：两个都允许 loopback，但必须建立 2 条连接。
func TestClientCacheDifferentCIDRKeysDoNotShareConnections(t *testing.T) {
	resetClientCache()
	srv, counter := newCountingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"v":1}`))
	})
	readInt(t, cacheTestOptions(srv.URL, "127.0.0.1/32"), "v", 1)
	readInt(t, cacheTestOptions(srv.URL, "127.0.0.0/8"), "v", 1)
	if got := counter.opened.Load(); got != 2 {
		t.Fatalf("different CIDR configs opened %d TCP connections, want 2", got)
	}
	if got := clientCacheSize(); got != 2 {
		t.Fatalf("cache size = %d, want 2", got)
	}
}

// TestClientCacheDifferentCAKeysDoNotShareConnections 验证 CA PEM 不同的配置不复用
// 连接池（不同信任边界不共享传输层）。两个 bundle 都信任目标服务器，但 PEM 不同。
func TestClientCacheDifferentCAKeysDoNotShareConnections(t *testing.T) {
	resetClientCache()
	var requests atomic.Int32
	srv, counter := newCountingTLSServer(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"v":1}`))
	})
	other, _ := newCountingTLSServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"v":1}`))
	})
	certA := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	certB := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: other.Certificate().Raw})
	bundleA := string(certA)
	bundleB := string(append(append([]byte{}, certA...), certB...))

	base := Options{URL: srv.URL, TimeoutMS: 2000, AllowedCIDRs: []string{"127.0.0.1/32"}, CAPEM: bundleA}
	readInt(t, base, "v", 1)
	otherBundle := base
	otherBundle.CAPEM = bundleB
	readInt(t, otherBundle, "v", 1)
	if got := requests.Load(); got != 2 {
		t.Fatalf("server saw %d requests, want 2", got)
	}
	if got := counter.opened.Load(); got != 2 {
		t.Fatalf("different CA bundles opened %d TCP connections, want 2", got)
	}
	if got := clientCacheSize(); got != 2 {
		t.Fatalf("cache size = %d, want 2", got)
	}
}

// TestClientCacheBoundedAndEvictsIdle 验证：超过 16 个配置时淘汰最久未用条目，
// 并关闭被淘汰 Transport 的空闲连接；继续插入大量配置 map 也不会无限增长。
func TestClientCacheBoundedAndEvictsIdle(t *testing.T) {
	resetClientCache()
	srv, counter := newCountingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"v":1}`))
	})
	base := cacheTestOptions(srv.URL)
	readInt(t, base, "v", 1) // 建立并保留 1 条空闲 keep-alive 连接
	if got := counter.opened.Load(); got != 1 {
		t.Fatalf("first read opened %d TCP connections, want 1", got)
	}

	// 用不同的 CIDR 集合把缓存填满到上限（base 此时是最久未用条目）。
	for i := 0; i < clientCacheMaxEntries-1; i++ {
		filler := cacheTestOptions(srv.URL, "127.0.0.1/32", fmt.Sprintf("10.%d.0.0/16", i+1))
		if _, err := cachedClientFor(filler); err != nil {
			t.Fatalf("cachedClientFor(filler %d): %v", i, err)
		}
	}
	if got := clientCacheSize(); got != clientCacheMaxEntries {
		t.Fatalf("cache size = %d, want %d", got, clientCacheMaxEntries)
	}

	// 第 17 个配置触发淘汰 base；淘汰必须关闭其空闲连接。
	extra := cacheTestOptions(srv.URL, "127.0.0.1/32", "192.0.2.0/24")
	if _, err := cachedClientFor(extra); err != nil {
		t.Fatalf("cachedClientFor(extra): %v", err)
	}
	if got := clientCacheSize(); got != clientCacheMaxEntries {
		t.Fatalf("cache size after eviction = %d, want %d", got, clientCacheMaxEntries)
	}
	deadline := time.Now().Add(2 * time.Second)
	for counter.closed.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := counter.closed.Load(); got == 0 {
		t.Fatal("evicted transport kept its idle connection open")
	}

	// 继续插入大量不同配置：缓存始终有界。
	for i := 0; i < 64; i++ {
		config := cacheTestOptions(srv.URL, "127.0.0.1/32", fmt.Sprintf("172.%d.%d.0/24", i/256+16, i%256))
		if _, err := cachedClientFor(config); err != nil {
			t.Fatalf("cachedClientFor(bulk %d): %v", i, err)
		}
		if got := clientCacheSize(); got > clientCacheMaxEntries {
			t.Fatalf("cache size grew to %d, want <= %d", got, clientCacheMaxEntries)
		}
	}
}

// TestClientCacheStillRejectsRedirects 验证缓存 client 仍安装 CheckRedirect：
// 重定向不跟随（服务器只收到 1 个请求），且失败后同一配置仍可正常采集。
func TestClientCacheStillRejectsRedirects(t *testing.T) {
	resetClientCache()
	var requests atomic.Int32
	srv, _ := newCountingServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/target", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`{"v":1}`))
	})
	o := cacheTestOptions(srv.URL + "/redirect")
	if _, err := Read(context.Background(), o, Source{JSONPath: "v"}, "int32"); err == nil {
		t.Fatal("redirect was accepted")
	} else if !strings.Contains(err.Error(), "redirects forbidden") {
		t.Fatalf("redirect error = %v, want redirects forbidden", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("server saw %d requests, want 1 (redirect must not be followed)", got)
	}
	// 缓存 client 在重定向失败后仍可继续服务普通请求。
	o.URL = srv.URL
	readInt(t, o, "v", 1)
}

// TestClientCacheStillEnforcesAllowedCIDRs 验证复用连接池不会跳过 AllowCIDRs：
// 同一个缓存 client 请求允许范围外的字面量地址（IPv6 loopback）时，DialContext
// 必须拒绝且不建立 TCP 连接。
func TestClientCacheStillEnforcesAllowedCIDRs(t *testing.T) {
	resetClientCache()
	srv, counter := newCountingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"v":1}`))
	})
	o := cacheTestOptions(srv.URL)
	readInt(t, o, "v", 1)
	if got := clientCacheSize(); got != 1 {
		t.Fatalf("cache size = %d, want 1", got)
	}
	before := counter.opened.Load()

	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	blocked := o
	blocked.URL = "http://[::1]:" + target.Port() + "/"
	if _, err := Read(context.Background(), blocked, Source{JSONPath: "v"}, "int32"); err == nil {
		t.Fatal("address outside AllowedCIDRs was accepted")
	} else if !strings.Contains(err.Error(), "outside allowed CIDRs") {
		t.Fatalf("blocked dial error = %v, want outside allowed CIDRs", err)
	}
	if got := counter.opened.Load(); got != before {
		t.Fatal("address outside AllowedCIDRs opened a TCP connection")
	}
	if got := clientCacheSize(); got != 1 {
		t.Fatalf("blocked request created a new cache entry (size = %d)", got)
	}
}

// TestClientCacheConcurrentAccess 模拟 collector 多 worker 并发使用同一配置：
// 不应报错，且只创建一个缓存条目（-race 下验证缓存锁）。
func TestClientCacheConcurrentAccess(t *testing.T) {
	resetClientCache()
	srv, _ := newCountingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"v":1}`))
	})
	o := cacheTestOptions(srv.URL)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if _, err := Read(context.Background(), o, Source{JSONPath: "v"}, "int32"); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Read: %v", err)
	}
	if got := clientCacheSize(); got != 1 {
		t.Fatalf("cache size after concurrent reads = %d, want 1", got)
	}
}

// TestResetClientCache 验证测试用 reset 会清空缓存（同一配置 reset 后重新创建）。
func TestResetClientCache(t *testing.T) {
	resetClientCache()
	first, err := cachedClientFor(Options{AllowedCIDRs: []string{"127.0.0.1/32"}})
	if err != nil {
		t.Fatalf("cachedClientFor: %v", err)
	}
	if got := clientCacheSize(); got != 1 {
		t.Fatalf("cache size = %d, want 1", got)
	}
	resetClientCache()
	if got := clientCacheSize(); got != 0 {
		t.Fatalf("cache size after reset = %d, want 0", got)
	}
	second, err := cachedClientFor(Options{AllowedCIDRs: []string{"127.0.0.1/32"}})
	if err != nil {
		t.Fatalf("cachedClientFor after reset: %v", err)
	}
	if first == second {
		t.Fatal("reset did not drop the cached client")
	}
	resetClientCache()
}
