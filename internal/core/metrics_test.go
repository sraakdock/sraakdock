package core

import (
	"fmt"
	"testing"
	"time"
)

func TestMetricsRatesAndTotals(t *testing.T) {
	var m monitor
	start := time.Now().Add(-10 * time.Second)
	for i := range 5 {
		at := start.Add(time.Duration(i) * sampleEvery)
		// Node a: 2 cores half busy. Node b: 6 cores idle.
		m.add(fmt.Sprintf("sdm1 a %d %d 2 1000 400 5000 3000 %d %d", 1000+i*400, 500+i*200, i*4000, i*2000), at)
		m.add(fmt.Sprintf("sdm1 b %d %d 6 3000 1000 5000 1000 0 0", 1000+i*1200, 1000+i*1200), at.Add(300*time.Millisecond))
	}
	m.add("garbage", start)
	h := m.samples([]string{"a", "b"})
	if len(h["a"]) != 4 {
		t.Fatalf("want 4 samples, got %d", len(h["a"]))
	}
	a := h["a"][3]
	if a.CPU != 50 || a.Rx != 2000 || a.Tx != 1000 || a.MemUsed != 600*1024 || a.DiskUsed != 2000*1024 {
		t.Fatalf("node a: %+v", a)
	}
	total := combine(h, start.Add(9*time.Second))
	if len(total) == 0 {
		t.Fatal("no combined samples")
	}
	last := total[len(total)-1]
	if last.CPU != 12.5 || last.Cores != 8 || last.MemTotal != 4000*1024 || last.Rx != 2000 {
		t.Fatalf("total: %+v", last)
	}
	if got := combine(h, start.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("stale nodes were counted: %v", got)
	}
}
