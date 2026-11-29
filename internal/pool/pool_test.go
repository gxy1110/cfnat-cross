package pool

import (
	"testing"

	"cfnat-cross/internal/model"
)

func results() []model.Result {
	return []model.Result{
		{IP: "1.1.1.1", Port: 443, DelayMs: 100},
		{IP: "2.2.2.2", Port: 443, DelayMs: 200},
		{IP: "3.3.3.3", Port: 443, DelayMs: 300},
	}
}

func TestLeastConn(t *testing.T) {
	p := New("least-conn")
	p.Replace(results())
	l1, ok := p.Pick(nil)
	if !ok || l1.Result().IP != "1.1.1.1" {
		t.Fatalf("first pick = %+v", l1)
	}
	l2, ok := p.Pick(nil)
	if !ok || l2.Result().IP != "2.2.2.2" {
		t.Fatalf("second pick = %+v", l2)
	}
	l1.Done(true)
	l3, ok := p.Pick(nil)
	if !ok || l3.Result().IP != "1.1.1.1" {
		t.Fatalf("after release pick = %+v", l3)
	}
	l2.Done(true)
	l3.Done(true)
}

func TestFailureBackoff(t *testing.T) {
	p := New("least-conn")
	p.Replace(results())
	l, _ := p.Pick(nil)
	l.Done(false)
	l2, ok := p.Pick(map[string]struct{}{l.Result().IP: {}})
	if !ok || l2.Result().IP == l.Result().IP {
		t.Fatalf("exclude failed pick = %+v", l2)
	}
	l2.Done(true)
	// 失败的那个 IP 在冷却期内不应被优先选中。
	l3, _ := p.Pick(nil)
	if l3.Result().IP == l.Result().IP {
		t.Fatalf("failed IP should be cooling down")
	}
	l3.Done(true)
}

func TestReplaceKeepsActive(t *testing.T) {
	p := New("least-conn")
	p.Replace(results())
	l, _ := p.Pick(nil)
	p.Replace(results())
	if got := p.Stats()["1.1.1.1"]; got != 1 {
		t.Fatalf("active = %d", got)
	}
	l.Done(true)
	if got := p.Stats()["1.1.1.1"]; got != 0 {
		t.Fatalf("active after done = %d", got)
	}
	if p.Len() != 3 {
		t.Fatalf("len = %d", p.Len())
	}
}

func TestEmptyPool(t *testing.T) {
	p := New("")
	if _, ok := p.Pick(nil); ok {
		t.Fatal("empty pool should not pick")
	}
}
