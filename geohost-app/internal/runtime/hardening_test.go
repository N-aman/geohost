package runtime

import (
	"strings"
	"testing"
)

func TestGenerateDockerfileForProjectNamespacedCaches(t *testing.T) {
	for _, fw := range []struct {
		name string
		det  DetectedProject
		want string
	}{
		{"node", DetectedProject{Framework: "node", BuildCommand: "npm run build", ContainerPort: 3000}, "id=geohost-npm-p42"},
		{"python", DetectedProject{Framework: "python", ContainerPort: 8000}, "id=geohost-pip-p42"},
		{"go", DetectedProject{Framework: "go", ContainerPort: 8080}, "id=geohost-gomod-p42"},
	} {
		t.Run(fw.name, func(t *testing.T) {
			df, err := GenerateDockerfileForProject(fw.det, fw.det.ContainerPort, "", true, 42)
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if !strings.Contains(df, fw.want) {
				t.Fatalf("expected namespaced BuildKit cache %q in:\n%s", fw.want, df)
			}
		})
	}
}

func TestSnapshotSlotAllocationNoCollision(t *testing.T) {
	sm := NewSnapshotManager(t.TempDir())
	s1, err := sm.allocSlot(1)
	if err != nil {
		t.Fatalf("allocSlot(1): %v", err)
	}
	// Previously 1 and 181 collided on projectID % 180
	s2, err := sm.allocSlot(181)
	if err != nil {
		t.Fatalf("allocSlot(181): %v", err)
	}
	if s1 == s2 {
		t.Fatalf("expected collision-free slots for 1 and 181, both got %d", s1)
	}
	sm.freeSlot(s1)
	sm.freeSlot(s2)
}
