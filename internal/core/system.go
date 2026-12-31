package core

import (
	"context"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/moby/moby/client"
	"github.com/robfig/cron/v3"
	"github.com/sraakdock/sraakdock/internal/model"
)

type Disk struct {
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
	// Level is ok, warning (80% used) or critical (90% used).
	Level string `json:"level"`
}

func diskLevel(total, free uint64) string {
	if total == 0 {
		return "ok"
	}
	switch used := float64(total-free) / float64(total); {
	case used >= 0.9:
		return "critical"
	case used >= 0.8:
		return "warning"
	}
	return "ok"
}

// Disk reports usage of the filesystem holding the data directory.
func (c *Core) Disk() (Disk, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(c.Cfg.BaseDir, &st); err != nil {
		return Disk{}, err
	}
	d := Disk{Total: st.Blocks * uint64(st.Bsize), Free: st.Bavail * uint64(st.Bsize)}
	d.Level = diskLevel(d.Total, d.Free)
	return d, nil
}

type Image struct {
	ID      string    `json:"id"`
	Tags    []string  `json:"tags"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
}

// UnusedImages lists local images that no container, service or recent version
// of an app needs. keepLast successful versions of each app are kept.
func (c *Core) UnusedImages(ctx context.Context, keepLast int) ([]Image, error) {
	if keepLast < 0 {
		return nil, Invalid("keepLast cannot be negative")
	}
	apps, err := c.Store.Apps()
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{c.Cfg.NginxImage: true, c.Cfg.RegistryImage: true, c.Cfg.CertbotImage: true}
	for _, a := range apps {
		builds, err := c.Store.Builds(a.Name)
		if err != nil {
			return nil, err
		}
		kept := 0
		for _, b := range builds { // newest first
			inProgress := b.Status == model.BuildRunning || b.Status == model.BuildQueued
			recent := b.Status == model.BuildSuccess && kept < keepLast
			if recent {
				kept++
			}
			if b.Image != "" && (inProgress || recent || b.Version == a.DeployedVersion) {
				keep[b.Image] = true
			}
		}
	}
	services, err := c.Docker.API.ServiceList(ctx, client.ServiceListOptions{})
	if err != nil {
		return nil, err
	}
	for _, s := range services.Items {
		if cs := s.Spec.TaskTemplate.ContainerSpec; cs != nil {
			keep[trimDigest(cs.Image)] = true
		}
	}
	containers, err := c.Docker.API.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	for _, ct := range containers.Items {
		used[ct.ImageID] = true
		keep[trimDigest(ct.Image)] = true
	}
	images, err := c.Docker.API.ImageList(ctx, client.ImageListOptions{})
	if err != nil {
		return nil, err
	}
	out := []Image{}
	for _, im := range images.Items {
		if used[im.ID] || slices.ContainsFunc(im.RepoTags, func(t string) bool {
			// The control image is tagged sraakdock:<version> or ends in /sraakdock.
			return keep[t] || strings.Contains(t, "sraakdock:")
		}) {
			continue
		}
		out = append(out, Image{ID: im.ID, Tags: nonNil(im.RepoTags), Size: im.Size, Created: time.Unix(im.Created, 0).UTC()})
	}
	return out, nil
}

func trimDigest(image string) string {
	name, _, _ := strings.Cut(image, "@")
	return name
}

// DeleteImages removes the given images if they are still unused.
func (c *Core) DeleteImages(ctx context.Context, ids []string, keepLast int) (int, error) {
	unused, err := c.UnusedImages(ctx, keepLast)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, im := range unused {
		if ids != nil && !slices.Contains(ids, im.ID) {
			continue
		}
		if _, err := c.Docker.API.ImageRemove(ctx, im.ID, client.ImageRemoveOptions{Force: true, PruneChildren: true}); err != nil {
			c.Log.Warn("removing image", "id", im.ID, "error", err)
			continue
		}
		n++
	}
	return n, nil
}

func (c *Core) SetCleanup(s model.CleanupSchedule) error {
	if s.KeepLast < 0 {
		return Invalid("keepLast cannot be negative")
	}
	if s.Enabled {
		if _, err := cron.ParseStandard(s.Cron); err != nil {
			return Invalid("invalid cron schedule: %v", err)
		}
	}
	if err := c.Store.UpdateSettings(func(x *model.Settings) error { x.Cleanup = s; return nil }); err != nil {
		return err
	}
	c.scheduleCleanup()
	return nil
}

// scheduleCleanup (re)starts the automatic cleanup job. Times are UTC.
func (c *Core) scheduleCleanup() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cron != nil {
		c.cron.Stop()
		c.cron = nil
	}
	s, err := c.settings()
	if err != nil || !s.Cleanup.Enabled {
		return
	}
	runner := cron.New(cron.WithLocation(time.UTC))
	if _, err := runner.AddFunc(s.Cleanup.Cron, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		n, err := c.DeleteImages(ctx, nil, s.Cleanup.KeepLast)
		c.Log.Info("automatic disk cleanup", "removed", n, "error", err)
	}); err != nil {
		c.Log.Error("scheduling cleanup", "error", err)
		return
	}
	runner.Start()
	c.cron = runner
}
