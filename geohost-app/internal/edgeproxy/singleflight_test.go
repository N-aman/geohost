package edgeproxy

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSingleflightCoalescesConcurrentRequests(t *testing.T) {
	sf := NewSingleflight()
	var calls atomic.Int32
	var wg sync.WaitGroup
	var sharedCount atomic.Int32

	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			val, err, shared := sf.Do("GET:/home", func() ([]byte, error) {
				calls.Add(1)
				time.Sleep(25 * time.Millisecond)
				return []byte("cached-body"), nil
			})
			if err != nil || string(val) != "cached-body" {
				t.Errorf("unexpected result: val=%q err=%v", string(val), err)
			}
			if shared {
				sharedCount.Add(1)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("expected exactly 1 underlying call, got %d", calls.Load())
	}
	if sharedCount.Load() != 11 {
		t.Fatalf("expected 11 shared callers, got %d", sharedCount.Load())
	}
}
