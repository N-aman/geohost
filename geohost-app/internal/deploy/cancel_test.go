package deploy

import (
	"context"
	"strings"
	"testing"

	"geohost/internal/redact"
)

func TestManagerCancelDeployment(t *testing.T) {
	m := &Manager{
		subs:      make(map[int64][]chan string),
		logBuf:    make(map[int64]*strings.Builder),
		redactors: make(map[int64]*redact.Redactor),
		cancels:   make(map[int64]context.CancelFunc),
	}
	called := false
	_, cancel := context.WithCancel(context.Background())
	m.registerCancel(77, func() {
		called = true
		cancel()
	})
	if !m.CancelDeployment(77) || !called {
		t.Fatal("expected CancelDeployment to invoke registered cancel")
	}
	if m.CancelDeployment(77) {
		t.Fatal("second CancelDeployment must return false")
	}
	m.registerCancel(88, cancel)
	m.clearCancel(88)
	if m.CancelDeployment(88) {
		t.Fatal("cleared cancel must return false")
	}
}
