package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/sraakdock/sraakdock/internal/config"
)

type Release struct {
	Commit string `json:"commit"`
	Date   string `json:"date"`
}

type Update struct {
	Current   Release `json:"current"`
	Latest    Release `json:"latest"`
	Available bool    `json:"available"`
}

// CheckUpdate compares this build with the published image. Nothing about this
// installation is sent, and it only runs when asked for.
func (c *Core) CheckUpdate(ctx context.Context) (*Update, error) {
	latest, err := publishedRelease(ctx, "https://"+c.Cfg.UpdateRegistry, c.Cfg.UpdateRepository, runtime.GOARCH)
	if err != nil {
		return nil, Invalid("cannot read the published image: %v", err)
	}
	u := &Update{Current: Release{config.Commit, config.CommitDate}, Latest: *latest}
	u.Available = newer(u.Current, u.Latest)
	return u, nil
}

// newer reports whether latest is a later commit. A build that is ahead of the
// published image, such as one made from a checkout, is not offered a downgrade.
func newer(current, latest Release) bool {
	if current.Commit == "" || current.Commit == latest.Commit {
		return false
	}
	was, err1 := time.Parse(time.RFC3339, current.Date)
	now, err2 := time.Parse(time.RFC3339, latest.Date)
	return err1 != nil || err2 != nil || now.After(was)
}

// publishedRelease reads the labels of the latest image, without pulling it.
func publishedRelease(ctx context.Context, registry, repo, arch string) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var token string
	get := func(url string, into any) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Accept", strings.Join([]string{
			"application/vnd.oci.image.index.v1+json", "application/vnd.oci.image.manifest.v1+json",
			"application/vnd.docker.distribution.manifest.list.v2+json", "application/vnd.docker.distribution.manifest.v2+json",
		}, ", "))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("the registry answered %s", res.Status)
		}
		return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(into)
	}

	var auth struct{ Token string }
	if err := get(registry+"/token?scope=repository:"+repo+":pull", &auth); err != nil {
		return nil, err
	}
	token = auth.Token

	type manifest struct {
		Manifests []struct {
			Digest   string
			Platform struct{ OS, Architecture string }
		}
		Config struct{ Digest string }
	}
	base := registry + "/v2/" + repo
	var m manifest
	if err := get(base+"/manifests/latest", &m); err != nil {
		return nil, err
	}
	for _, p := range m.Manifests {
		if p.Platform.OS == "linux" && p.Platform.Architecture == arch {
			digest := p.Digest
			m = manifest{}
			if err := get(base+"/manifests/"+digest, &m); err != nil {
				return nil, err
			}
			break
		}
	}
	if m.Config.Digest == "" {
		return nil, errors.New("there is no image for this processor")
	}
	var image struct {
		Config struct{ Labels map[string]string }
	}
	if err := get(base+"/blobs/"+m.Config.Digest, &image); err != nil {
		return nil, err
	}
	r := &Release{image.Config.Labels["org.opencontainers.image.revision"], image.Config.Labels["org.opencontainers.image.created"]}
	if r.Commit == "" {
		return nil, errors.New("the image does not record its version")
	}
	return r, nil
}
