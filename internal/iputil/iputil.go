// Package iputil 提供 Cloudflare IP 段、IP 列表解析与随机抽样工具。
package iputil

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math/big"
	"math/rand"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

// BuiltinV4 是 Cloudflare 官方 IPv4 段的兜底副本。
var BuiltinV4 = []string{
	"173.245.48.0/20",
	"103.21.244.0/22",
	"103.22.200.0/22",
	"103.31.4.0/22",
	"141.101.64.0/18",
	"108.162.192.0/18",
	"190.93.240.0/20",
	"188.114.96.0/20",
	"197.234.240.0/22",
	"198.41.128.0/17",
	"162.158.0.0/15",
	"104.16.0.0/13",
	"104.24.0.0/14",
	"172.64.0.0/13",
	"131.0.72.0/22",
}

// BuiltinV6 是 Cloudflare 官方 IPv6 段的兜底副本。
var BuiltinV6 = []string{
	"2400:cb00::/32",
	"2606:4700::/32",
	"2803:f800::/32",
	"2405:b500::/32",
	"2405:8100::/32",
	"2a06:98c0::/29",
	"2c0f:f248::/32",
}

// Item 是一个待测目标。
type Item struct {
	IP   string
	Port int
}

// Addr 返回 host:port。
func (i Item) Addr() string {
	return net.JoinHostPort(i.IP, strconv.Itoa(i.Port))
}

// FetchOfficial 拉取官方 IP 段；失败时返回内置副本。
func FetchOfficial(ctx context.Context, v6 bool, cachePath string) ([]string, error) {
	url := "https://www.cloudflare.com/ips-v4"
	fallback := BuiltinV4
	if v6 {
		url = "https://www.cloudflare.com/ips-v6"
		fallback = BuiltinV6
	}
	cli := &http.Client{Timeout: 12 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err == nil {
		req.Header.Set("User-Agent", "cfnat-cross/1.0")
		if resp, err := cli.Do(req); err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
			resp.Body.Close()
			if resp.StatusCode == 200 {
				cidrs := parseCIDRLines(string(body))
				if len(cidrs) > 0 {
					if cachePath != "" {
						_ = os.WriteFile(cachePath, []byte(strings.Join(cidrs, "\n")+"\n"), 0o644)
					}
					return cidrs, nil
				}
			}
		}
	}
	if cachePath != "" {
		if data, err := os.ReadFile(cachePath); err == nil {
			if cidrs := parseCIDRLines(string(data)); len(cidrs) > 0 {
				return cidrs, fmt.Errorf("在线获取失败，使用本地缓存")
			}
		}
	}
	return append([]string(nil), fallback...), fmt.Errorf("在线获取失败，使用内置 IP 段")
}

func parseCIDRLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
		if line == "" {
			continue
		}
		if _, err := netip.ParsePrefix(line); err == nil {
			out = append(out, line)
		}
	}
	return out
}

// ParseList 解析自定义 IP 文件，支持 IP、IP:端口、CIDR 与 # 注释。
func ParseList(r io.Reader, defaultPort int) ([]Item, error) {
	items := make([]Item, 0, 256)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimPrefix(strings.TrimSpace(sc.Text()), "\ufeff")
		if i := strings.Index(line, "#"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		if strings.Contains(line, "/") {
			expanded, err := ExpandCIDR(line, 65536)
			if err != nil {
				continue
			}
			for _, ip := range expanded {
				items = append(items, Item{IP: ip, Port: defaultPort})
			}
			continue
		}
		if it, ok := ParseItem(line, defaultPort); ok {
			items = append(items, it)
		}
	}
	return items, sc.Err()
}

// ParseItem 解析单个 IP 或 IP:端口。
func ParseItem(s string, defaultPort int) (Item, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Item{}, false
	}
	if ap, err := netip.ParseAddr(s); err == nil {
		return Item{IP: ap.String(), Port: defaultPort}, true
	}
	if host, port, err := net.SplitHostPort(s); err == nil {
		if ap, err := netip.ParseAddr(host); err == nil {
			if n, err := strconv.Atoi(port); err == nil && n > 0 && n <= 65535 {
				return Item{IP: ap.String(), Port: n}, true
			}
		}
	}
	// 兼容裸 IPv6（无端口、带冒号）
	if ap, err := netip.ParseAddr("[" + s + "]"); err == nil {
		return Item{IP: ap.String(), Port: defaultPort}, true
	}
	return Item{}, false
}

// ExpandCIDR 展开一个网段，最多返回 limit 个地址。
func ExpandCIDR(cidr string, limit int) ([]string, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(cidr))
	if err != nil {
		return nil, err
	}
	p = p.Masked()
	total := prefixSize(p)
	if total > uint64(limit) {
		return nil, fmt.Errorf("网段 %s 过大（%d 个地址），已跳过；请改用随机抽样", cidr, total)
	}
	out := make([]string, 0, total)
	for addr := p.Addr(); p.Contains(addr); addr = addr.Next() {
		out = append(out, addr.String())
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// Sample 在多个 CIDR 中按规模加权随机抽样 n 个不重复 IP。
func Sample(cidrs []string, n int, rnd *rand.Rand) []string {
	type block struct {
		p     netip.Prefix
		v4    bool
		base  uint32
		bits  int
		count uint64
	}
	blocks := make([]block, 0, len(cidrs))
	var total uint64
	for _, c := range cidrs {
		p, err := netip.ParsePrefix(strings.TrimSpace(c))
		if err != nil {
			continue
		}
		p = p.Masked()
		b := block{p: p, v4: p.Addr().Is4(), bits: p.Bits(), count: prefixSize(p)}
		if b.v4 {
			a4 := p.Addr().As4()
			b.base = binary.BigEndian.Uint32(a4[:])
		}
		if b.count > 1 {
			blocks = append(blocks, b)
			total += b.count
		}
	}
	seen := make(map[string]struct{}, n)
	out := make([]string, 0, n)
	if total == 0 {
		return out
	}
	for len(out) < n {
		pick := rnd.Uint64() % total
		var b block
		for _, blk := range blocks {
			if pick < blk.count {
				b = blk
				break
			}
			pick -= blk.count
		}
		if b.count == 0 {
			break
		}
		var ip string
		if b.v4 {
			offset := uint32(rnd.Uint64() % b.count)
			ip = netip.AddrFrom4(func() [4]byte {
				var a [4]byte
				binary.BigEndian.PutUint32(a[:], b.base+offset)
				return a
			}()).String()
		} else {
			off := new(big.Int).Rand(rnd, new(big.Int).SetUint64(b.count))
			ip = addV6(b.p.Addr(), off).String()
		}
		if _, dup := seen[ip]; dup {
			if uint64(len(seen)) >= total {
				break
			}
			continue
		}
		seen[ip] = struct{}{}
		out = append(out, ip)
	}
	return out
}

func prefixSize(p netip.Prefix) uint64 {
	bits := p.Addr().BitLen() - p.Bits()
	if bits >= 64 {
		// IPv6 无法精确计数，也给一个稳定的权重，避免多段相加溢出。
		return 1 << 48
	}
	return uint64(1) << uint(bits)
}

func addV6(base netip.Addr, off *big.Int) netip.Addr {
	a := base.As16()
	x := new(big.Int).SetBytes(a[:])
	x.Add(x, off)
	b := x.Bytes()
	var out [16]byte
	if len(b) > 16 {
		b = b[len(b)-16:]
	}
	copy(out[16-len(b):], b)
	return netip.AddrFrom16(out)
}

// IsPrivate 判断是否为内网/保留地址。
func IsPrivate(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return true
	}
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified()
}

// LookupIP 解析域名，返回第一个地址（用于连通性预检）。
func LookupIP(host string) string {
	addrs, err := net.LookupIP(host)
	if err != nil || len(addrs) == 0 {
		return ""
	}
	return addrs[0].String()
}
