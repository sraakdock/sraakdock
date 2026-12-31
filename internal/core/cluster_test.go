package core

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/sraakdock/sraakdock/internal/secure"
	"github.com/sraakdock/sraakdock/internal/store"
)

func TestNodePublicKeyIsStable(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	box, err := secure.NewBox(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	c := &Core{Store: st, Box: box}
	first, err := c.NodePublicKey()
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.NodePublicKey()
	if err != nil {
		t.Fatal(err)
	}
	if first != second || !strings.HasPrefix(first, "ssh-ed25519 ") {
		t.Fatalf("unexpected keys %q and %q", first, second)
	}
	s, err := st.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s.NodeKeyEnc, "PRIVATE KEY") {
		t.Fatal("the private key is stored unencrypted")
	}
}
