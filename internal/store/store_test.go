package store

import (
	"path/filepath"
	"testing"

	"github.com/sraakdock/sraakdock/internal/model"
)

func TestBuildVersionsAndPruning(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for range 5 {
		b, err := s.AddBuild("a", model.Source{Type: model.SourceImage, Content: "nginx"})
		if err != nil {
			t.Fatal(err)
		}
		b.Status = model.BuildSuccess
		s.SetBuild(b)
	}
	if err := s.PruneBuilds("a", 2, 1); err != nil {
		t.Fatal(err)
	}
	builds, _ := s.Builds("a")
	var versions []int
	for _, b := range builds {
		versions = append(versions, b.Version)
	}
	if len(versions) != 3 || versions[0] != 5 || versions[1] != 4 || versions[2] != 1 {
		t.Fatalf("kept %v", versions)
	}
}
