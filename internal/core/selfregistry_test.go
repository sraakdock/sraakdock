package core

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/proxy"
	"github.com/sraakdock/sraakdock/internal/secure"
	"github.com/sraakdock/sraakdock/internal/store"
)

func TestRegistryStorage(t *testing.T) {
	box, err := secure.NewBox(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &Core{Box: box, Cfg: cfg}

	q := RegistryStorage{Type: "s3", Bucket: "images", AccessKey: "key", SecretKey: "secret",
		Endpoint: "http://minio:9000/", PathStyle: true, Folder: "/registry/"}
	saved, err := c.s3Storage(q, nil)
	if err != nil {
		t.Fatal(err)
	}
	q.SecretKey = ""
	if again, err := c.s3Storage(q, saved); err != nil || again.SecretKeyEnc != saved.SecretKeyEnc {
		t.Fatalf("an unchanged account should keep its secret: %v", err)
	}
	q.Endpoint = "http://elsewhere:9000"
	if _, err := c.s3Storage(q, saved); err == nil {
		t.Fatal("the saved secret must not be sent to a new endpoint")
	}

	spec, err := c.registrySpec(saved)
	if err != nil {
		t.Fatal(err)
	}
	env := spec.TaskTemplate.ContainerSpec.Env
	for _, want := range []string{"REGISTRY_STORAGE=s3", "REGISTRY_STORAGE_S3_REGION=us-east-1",
		"REGISTRY_STORAGE_S3_SECRETKEY=secret", "REGISTRY_STORAGE_S3_REGIONENDPOINT=http://minio:9000",
		"REGISTRY_STORAGE_S3_SECURE=false", "REGISTRY_STORAGE_S3_ROOTDIRECTORY=/registry"} {
		if !slices.Contains(env, want) {
			t.Errorf("missing %s", want)
		}
	}
	if spec.EndpointSpec != nil {
		t.Error("the registry must not publish a port")
	}
	again, _ := c.registrySpec(saved)
	local, _ := c.registrySpec(nil)
	if spec.Labels[registryLabel] != again.Labels[registryLabel] || spec.Labels[registryLabel] == local.Labels[registryLabel] {
		t.Error("the label should change with the storage and only then")
	}
}

func TestRenameImagePrefix(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.PutApp(&model.App{Name: "web"}); err != nil {
		t.Fatal(err)
	}
	for _, image := range []string{"registry.example.com:996/sd-img-web:1", "ghcr.io/other:1"} {
		b, err := st.AddBuild("web", model.Source{Type: "image"})
		if err != nil {
			t.Fatal(err)
		}
		b.Image = image
		if err := st.SetBuild(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RenameImagePrefix("registry.example.com:996/", "registry.example.com/"); err != nil {
		t.Fatal(err)
	}
	got, err := st.ImagesWithPrefix("registry.example.com/")
	if err != nil || len(got) != 1 || got[0] != "registry.example.com/sd-img-web:1" {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestRegistryProxy(t *testing.T) {
	out, err := proxy.Render(proxy.RegistryTemplate, proxy.Registry{Domain: "registry.example.com", Upstream: "sraakdock-registry:5000"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"listen 443 ssl", "client_max_body_size 0", "set $registry http://sraakdock-registry:5000"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
}
