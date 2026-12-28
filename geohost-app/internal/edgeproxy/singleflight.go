package edgeproxy

import "sync"

type sfCall struct {
	wg  sync.WaitGroup
	val []byte
	err error
}

// Singleflight deduplicates concurrent identical cache-miss fetches inside edgeproxy
// to shield tenant apps and databases from thundering-herd spikes.
type Singleflight struct {
	mu    sync.Mutex
	calls map[string]*sfCall
}

func NewSingleflight() *Singleflight {
	return &Singleflight{calls: make(map[string]*sfCall)}
}

// Do executes fn once per key while callers share the same result (shared=true for followers).
func (sf *Singleflight) Do(key string, fn func() ([]byte, error)) (val []byte, err error, shared bool) {
	sf.mu.Lock()
	if c, ok := sf.calls[key]; ok {
		sf.mu.Unlock()
		c.wg.Wait()
		return c.val, c.err, true
	}
	c := &sfCall{}
	c.wg.Add(1)
	sf.calls[key] = c
	sf.mu.Unlock()

	defer func() {
		sf.mu.Lock()
		delete(sf.calls, key)
		sf.mu.Unlock()
		c.wg.Done()
	}()
	c.val, c.err = fn()
	return c.val, c.err, false
}
