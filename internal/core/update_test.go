package core

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPublishedRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" && r.Header.Get("Authorization") != "Bearer t" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body := map[string]string{
			"/token":                       `{"token":"t"}`,
			"/v2/o/r/manifests/latest":     `{"manifests":[{"digest":"sha256:arm","platform":{"os":"linux","architecture":"arm64"}},{"digest":"sha256:amd","platform":{"os":"linux","architecture":"amd64"}}]}`,
			"/v2/o/r/manifests/sha256:amd": `{"config":{"digest":"sha256:cfg"}}`,
			"/v2/o/r/blobs/sha256:cfg":     `{"config":{"Labels":{"org.opencontainers.image.revision":"abc","org.opencontainers.image.created":"2027-01-02T00:00:00Z"}}}`,
		}[r.URL.Path]
		if body == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		io.WriteString(w, body)
	}))
	defer srv.Close()

	r, err := publishedRelease(context.Background(), srv.URL, "o/r", "amd64")
	if err != nil || r.Commit != "abc" {
		t.Fatal(r, err)
	}
	if _, err := publishedRelease(context.Background(), srv.URL, "o/missing", "amd64"); err == nil {
		t.Fatal("a missing image must be an error")
	}
	for _, c := range []struct {
		current Release
		want    bool
	}{
		{Release{"old", "2027-01-01T00:00:00Z"}, true},
		{Release{"abc", "2027-01-02T00:00:00Z"}, false},
		{Release{"ahead", "2027-01-03T00:00:00Z"}, false},
		{Release{}, false},
	} {
		if got := newer(c.current, *r); got != c.want {
			t.Error(c.current, got)
		}
	}
}
