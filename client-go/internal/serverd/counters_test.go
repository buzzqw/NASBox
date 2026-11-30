package serverd

import (
	"sync"
	"testing"
)

func TestConcurrentCountersReadWrite(t *testing.T) {
	ctx := &Context{StateDir: t.TempDir()}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			ctx.updateCounters(func(s *serverCounters) { s.Dedup.Queries++ })
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = ctx.countersLines()
		}
	}()
	wg.Wait()
}
