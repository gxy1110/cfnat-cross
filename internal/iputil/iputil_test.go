package iputil

import (
	"math/rand"
	"net/netip"
	"strings"
	"testing"
)

func TestParseItem(t *testing.T) {
	cases := []struct {
		in   string
		ip   string
		port int
		ok   bool
	}{
		{"1.1.1.1", "1.1.1.1", 443, true},
		{"1.1.1.1:8443", "1.1.1.1", 8443, true},
		{"[2606:4700::1]:443", "2606:4700::1", 443, true},
		{"2606:4700::1", "2606:4700::1", 443, true},
		{"not-an-ip", "", 0, false},
		{"", "", 0, false},
	}
	for _, c := range cases {
		got, ok := ParseItem(c.in, 443)
		if ok != c.ok {
			t.Fatalf("ParseItem(%q) ok=%v want %v", c.in, ok, c.ok)
		}
		if ok && (got.IP != c.ip || got.Port != c.port) {
			t.Fatalf("ParseItem(%q) = %+v", c.in, got)
		}
	}
}

func TestExpandCIDR(t *testing.T) {
	ips, err := ExpandCIDR("192.0.2.0/30", 16)
	if err != nil {
		t.Fatal(err)
	}
	if len(ips) != 4 || ips[0] != "192.0.2.0" || ips[3] != "192.0.2.3" {
		t.Fatalf("unexpected: %v", ips)
	}
	if _, err := ExpandCIDR("104.16.0.0/13", 10); err == nil {
		t.Fatal("expected error for huge cidr")
	}
}

func TestSample(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	got := Sample([]string{"104.16.0.0/13", "172.64.0.0/13"}, 200, rnd)
	if len(got) != 200 {
		t.Fatalf("len = %d", len(got))
	}
	seen := map[string]bool{}
	for _, ip := range got {
		a, err := netip.ParseAddr(ip)
		if err != nil {
			t.Fatalf("bad ip %q", ip)
		}
		if strings.Contains(ip, ":") {
			t.Fatalf("unexpected v6 %q", ip)
		}
		if seen[ip] {
			t.Fatalf("duplicate %q", ip)
		}
		seen[ip] = true
		if !netip.MustParsePrefix("104.16.0.0/13").Contains(a) && !netip.MustParsePrefix("172.64.0.0/13").Contains(a) {
			t.Fatalf("ip %q outside ranges", ip)
		}
	}
}

func TestParseList(t *testing.T) {
	in := "\ufeff# comment\n1.1.1.1\n1.0.0.0/30\n[2606:4700::1]:2053\n"
	items, err := ParseList(strings.NewReader(in), 443)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 6 {
		t.Fatalf("len = %d: %+v", len(items), items)
	}
	if items[len(items)-1].Port != 2053 {
		t.Fatalf("custom port lost: %+v", items[len(items)-1])
	}
}
