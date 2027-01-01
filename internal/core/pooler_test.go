package core

import (
	"strings"
	"testing"

	"github.com/sraakdock/sraakdock/internal/model"
)

func TestPoolerSettings(t *testing.T) {
	good := DefaultPooler
	good.Extra = "# comment\nserver_idle_timeout = 60\n\nquery_wait_timeout=30"
	if err := validatePooler(good); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(poolerConfig("main", good), "host=db-main port=5432") {
		t.Fatal("missing host")
	}
	for _, extra := range []string{"auth_type = trust", "listen_port = 1", "[databases]", "x = y\n%include /etc/passwd", "pool_mode = session", "nonsense"} {
		p := DefaultPooler
		p.Extra = extra
		if validatePooler(p) == nil {
			t.Errorf("%q was accepted", extra)
		}
	}
	for _, p := range []model.Pooler{{PoolMode: "other", MaxClientConn: 1, DefaultPoolSize: 1}, {PoolMode: "session", DefaultPoolSize: 1}, {PoolMode: "session", MaxClientConn: 1, DefaultPoolSize: 1, MinPoolSize: -1}} {
		if validatePooler(p) == nil {
			t.Errorf("%+v was accepted", p)
		}
	}
}
