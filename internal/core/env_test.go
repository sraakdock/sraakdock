package core

import (
	"slices"
	"testing"

	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/secure"
)

func TestSecretVariables(t *testing.T) {
	box, err := secure.NewBox([]byte("test key"))
	if err != nil {
		t.Fatal(err)
	}
	c := &Core{Box: box}
	saved, err := c.sealEnv(nil, []model.KeyValue{{Key: "PLAIN", Value: "a"}, {Key: "TOKEN", Value: "s3cret", Secret: true}})
	if err != nil {
		t.Fatal(err)
	}
	if saved[1].Value == "s3cret" || saved[1].Value == "" {
		t.Fatalf("secret is not encrypted: %q", saved[1].Value)
	}
	kept, err := c.sealEnv(saved, []model.KeyValue{{Key: "TOKEN", Secret: true}})
	if err != nil || kept[0].Value != saved[1].Value {
		t.Fatalf("an empty value must keep the secret: %v %v", kept, err)
	}
	got, err := c.envList(&model.App{EnvVars: saved})
	if err != nil || !slices.Equal(got, []string{"PLAIN=a", "TOKEN=s3cret"}) {
		t.Fatalf("got %v %v", got, err)
	}
	for _, bad := range []model.KeyValue{{Key: "TOKEN"}, {Key: "NEW", Secret: true}} {
		if _, err := c.sealEnv(saved, []model.KeyValue{bad}); err == nil {
			t.Fatalf("%+v must be refused", bad)
		}
	}
}
