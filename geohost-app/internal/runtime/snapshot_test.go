package runtime

import (
	"reflect"
	"testing"
)

func TestPatchOCISpec(t *testing.T) {
	raw := map[string]any{
		"process": map[string]any{"terminal": true, "args": []string{"sh"}},
		"root":    map[string]any{"path": "rootfs", "readonly": true},
	}
	got := PatchOCISpec(raw, []string{"/usr/local/bin/node", "-v"}, "gh-snap-1")
	proc := got["process"].(map[string]any)
	if proc["terminal"] != false {
		t.Fatalf("expected terminal=false")
	}
	if !reflect.DeepEqual(proc["args"], []string{"/usr/local/bin/node", "-v"}) {
		t.Fatalf("unexpected args: %v", proc["args"])
	}
	root := got["root"].(map[string]any)
	if root["readonly"] != false {
		t.Fatalf("expected readonly=false")
	}
	if got["hostname"] != "gh-snap-1" {
		t.Fatalf("unexpected hostname: %v", got["hostname"])
	}
}
