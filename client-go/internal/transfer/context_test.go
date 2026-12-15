package transfer

import (
	"context"
	"sync"
	"testing"
)

// SetContext (user pressing Cancel on the UI goroutine) races with readers
// on the runner goroutine. This hammers both sides; run with -race it
// catches an unsynchronized ctx field.
func TestTransferContextConcurrentAccess(t *testing.T) {
	tr := New(nil, nil)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				tr.SetContext(context.Background())
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if tr.context() == nil {
					t.Error("context() returned nil")
					return
				}
			}
		}()
	}
	wg.Wait()
}
