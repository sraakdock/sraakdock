package core

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/moby/moby/api/types/swarm"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/proxy"
)

func archive(t *testing.T, headers ...*tar.Header) string {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for _, h := range headers {
		if h.Typeflag == tar.TypeReg {
			h.Size = 1
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			w.Write([]byte("x"))
		}
	}
	w.Close()
	path := filepath.Join(t.TempDir(), "a.tar")
	os.WriteFile(path, buf.Bytes(), 0o600)
	return path
}

func TestExtractArchiveStaysInside(t *testing.T) {
	ok := archive(t, &tar.Header{Name: "./a/b", Typeflag: tar.TypeReg, Mode: 0o644})
	dir := t.TempDir()
	if err := extractArchive(ok, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a", "b")); err != nil {
		t.Fatal(err)
	}
	for name, headers := range map[string][]*tar.Header{
		"parent path":   {{Name: "../x", Typeflag: tar.TypeReg}},
		"absolute link": {{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "/etc"}},
		"escaping link": {{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "../.."}},
		"through a link": {
			{Name: "d/up", Typeflag: tar.TypeSymlink, Linkname: ".."},
			{Name: "d/up/up2", Typeflag: tar.TypeSymlink, Linkname: ".."},
			{Name: "up2/x", Typeflag: tar.TypeReg},
		},
	} {
		base := t.TempDir()
		inner := filepath.Join(base, "src")
		os.Mkdir(inner, 0o755)
		extractArchive(archive(t, headers...), inner)
		if entries, _ := os.ReadDir(base); len(entries) != 1 {
			t.Errorf("%s: wrote outside the project", name)
		}
	}
}

func TestWithin(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "Dockerfile"), nil, 0o600)
	os.Symlink("/etc/hosts", filepath.Join(dir, "evil"))
	if _, err := within(dir, "./Dockerfile"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"../x", "/etc/hosts", "evil", "missing"} {
		if _, err := within(dir, p); err == nil {
			t.Errorf("%s was accepted", p)
		}
	}
}

func TestValidRepo(t *testing.T) {
	for _, ok := range []string{"https://github.com/a/b.git", "git@github.com:a/b.git", "ssh://git@host:22/a.git"} {
		if err := validRepo(ok, "main"); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"--upload-pack=x", "file:///etc", "ext::sh -c id", "https://u:p@host/a"} {
		if validRepo(bad, "main") == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if validRepo("https://host/a", "-x") == nil {
		t.Error("option-like branch accepted")
	}
}

func TestSplitCommand(t *testing.T) {
	got, err := splitCommand(`certbot certonly -d '*.example.com' --x="a b"`)
	want := []string{"certbot", "certonly", "-d", "*.example.com", "--x=a b"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := splitCommand(`a "b`); err == nil {
		t.Fatal("unterminated quote accepted")
	}
}

func TestServiceOverride(t *testing.T) {
	c := &Core{NodeID: "manager"}
	spec, err := c.ServiceSpec(&model.App{Name: "a", InstanceCount: 1, DeployedVersion: 1,
		ServiceOverride: "TaskTemplate:\n  ContainerSpec:\n    CapabilityAdd: [NET_ADMIN]\n  resources:\n    Limits:\n      MemoryBytes: 1048576\nName: other"},
		"nginx", "")
	if err != nil {
		t.Fatal(err)
	}
	tt := spec.TaskTemplate
	if spec.Name != "sd-a" || tt.ContainerSpec.Image != "nginx" || tt.ContainerSpec.CapabilityAdd[0] != "NET_ADMIN" || tt.Resources.Limits.MemoryBytes != 1048576 {
		t.Fatalf("unexpected spec: %+v", spec)
	}
}

func TestPlacementAndUpdateOrder(t *testing.T) {
	c := &Core{NodeID: "manager"}
	app := &model.App{Name: "a", InstanceCount: 2, DeployedVersion: 1}
	local, _ := c.ServiceSpec(app, "sd-img-a:1", "")
	pushed, _ := c.ServiceSpec(app, "registry.example.com/sd-img-a:1", "")
	if len(local.TaskTemplate.Placement.Constraints) != 1 || len(pushed.TaskTemplate.Placement.Constraints) != 0 {
		t.Error("only unpushed images must be pinned to this server")
	}
	app.Volumes = []model.Volume{{ContainerPath: "/data", VolumeName: "data"}}
	stateful, _ := c.ServiceSpec(app, "x", "")
	if stateful.UpdateConfig.Order != swarm.UpdateOrderStopFirst || local.UpdateConfig.Order != swarm.UpdateOrderStartFirst {
		t.Error("wrong update order")
	}
}

type fakeNginx struct {
	fail     bool
	reloaded int
}

func (f *fakeNginx) Test(context.Context) error {
	if f.fail {
		return errors.New("bad config")
	}
	return nil
}
func (f *fakeNginx) Reload(context.Context) error { f.reloaded++; return nil }

func TestProxyRollsBackRejectedConfig(t *testing.T) {
	dir, n := t.TempDir(), &fakeNginx{}
	if err := proxy.Apply(context.Background(), dir, map[string]string{"nginx.conf": "good", "conf.d/a.conf": "a"}, n); err != nil {
		t.Fatal(err)
	}
	n.fail = true
	err := proxy.Apply(context.Background(), dir, map[string]string{"nginx.conf": "bad", "conf.d/b.conf": "b"}, n)
	if err == nil || n.reloaded != 1 {
		t.Fatal("a rejected config was loaded")
	}
	got, _ := os.ReadFile(filepath.Join(dir, "nginx.conf"))
	_, errA := os.Stat(filepath.Join(dir, "conf.d", "a.conf"))
	_, errB := os.Stat(filepath.Join(dir, "conf.d", "b.conf"))
	if string(got) != "good" || errA != nil || errB == nil {
		t.Fatal("the previous files were not restored")
	}
}

func TestDiskLevel(t *testing.T) {
	for free, want := range map[uint64]string{50: "ok", 20: "warning", 10: "critical"} {
		if got := diskLevel(100, free); got != want {
			t.Errorf("%d free: %s", free, got)
		}
	}
}

func TestProxyUnchanged(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"nginx.conf": "a", "conf.d/x.conf": "b"}
	if same, _ := proxy.Unchanged(dir, files); same {
		t.Fatal("nothing is written yet")
	}
	if err := proxy.Apply(context.Background(), dir, files, &fakeNginx{}); err != nil {
		t.Fatal(err)
	}
	if same, err := proxy.Unchanged(dir, files); !same || err != nil {
		t.Fatal("the same files must not need a reload", err)
	}
	files["conf.d/x.conf"] = "c"
	if same, _ := proxy.Unchanged(dir, files); same {
		t.Fatal("a change must be seen")
	}
}
