package runtime

import (
	"reflect"
	"testing"
)

func TestSelectImagesToPrune(t *testing.T) {
	tags := []string{
		"geohost/app-1:3",
		"geohost/app-1:4",
		"geohost/app-1:5",
		"geohost/app-1:6",
		"geohost/app-1:8",
	}
	protected := map[string]bool{
		"geohost/app-1:8": true, // active
		"geohost/app-1:4": true, // canary
	}
	got := SelectImagesToPrune(tags, 2, protected)
	// Non-protected sorted newest-first: [6, 5, 3] -> keep [6, 5], prune [3]
	want := []string{"geohost/app-1:3"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}
