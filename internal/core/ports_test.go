package core

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDockerfilePorts(t *testing.T) {
	for dockerfile, want := range map[string][]int{
		"FROM nginx\nEXPOSE 8000": {8000},
		"FROM node AS build\nEXPOSE 9000\nFROM nginx\nexpose 8000/tcp 53/udp":                             {8000},
		"FROM node AS base\nEXPOSE 3000\nFROM --platform=linux/amd64 base\nEXPOSE \\\n  3001 3000 # both": {3000, 3001},
		"FROM nginx":                                nil,
		"FROM nginx\nEXPOSE $PORT 80":               nil,
		"FROM nginx\n# EXPOSE 1\nRUN echo EXPOSE 2": nil,
	} {
		path := filepath.Join(t.TempDir(), "Dockerfile")
		os.WriteFile(path, []byte(dockerfile), 0o600)
		if got := dockerfilePorts(path); !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", dockerfile, got, want)
		}
	}
}
