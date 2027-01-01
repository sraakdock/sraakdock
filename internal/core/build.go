package core

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sraakdock/sraakdock/internal/config"
	"github.com/sraakdock/sraakdock/internal/model"
	"github.com/sraakdock/sraakdock/internal/store"
)

const localImagePrefix = "sd-img-"

var imageRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/:@-]*$`)

func (c *Core) notBuilding(app string) error {
	builds, err := c.Store.Builds(app)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(builds, func(b *model.Build) bool { return b.Status == model.BuildRunning || b.Status == model.BuildQueued }) {
		return Conflict("app %s has a build in progress", app)
	}
	return nil
}

// Deploy queues a build. Content of an archive source is a file under uploads.
func (c *Core) Deploy(app string, src model.Source) (*model.Build, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(app)
	if err != nil {
		return nil, err
	}
	switch src.Type {
	case model.SourceImage:
		src.Content = strings.TrimSpace(src.Content)
		if !imageRe.MatchString(src.Content) {
			return nil, Invalid("invalid image name")
		}
	case model.SourceFile:
		if strings.TrimSpace(src.Content) == "" {
			return nil, Invalid("nothing to build")
		}
	case model.SourceGit:
		if a.Git == nil {
			return nil, Invalid("the app has no git repository configured")
		}
	case model.SourceArchive:
	default:
		return nil, Invalid("unknown source type %q", src.Type)
	}
	b, err := c.Store.AddBuild(app, src)
	if err != nil {
		return nil, err
	}
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return b, nil
}

// Rollback redeploys the image of an earlier successful version.
func (c *Core) Rollback(ctx context.Context, app string, version int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(app)
	if err != nil {
		return err
	}
	b, err := c.Store.BuildByVersion(app, version)
	if errors.Is(err, store.ErrNotFound) || (err == nil && b.Status != model.BuildSuccess) {
		return NotFound("version %d cannot be deployed", version)
	}
	if err != nil {
		return err
	}
	old := *a
	a.DeployedVersion = version
	return c.commitApp(ctx, a, &old)
}

// buildWorker runs queued builds one at a time.
func (c *Core) buildWorker(ctx context.Context) {
	for {
		b, err := c.Store.NextQueued()
		if err == nil {
			c.registryMu.Lock()
			c.runBuild(ctx, b)
			c.registryMu.Unlock()
			continue
		}
		if !errors.Is(err, store.ErrNotFound) {
			c.Log.Error("reading the build queue", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		case <-time.After(30 * time.Second):
		}
	}
}

type buildLog struct {
	c  *Core
	id int64
}

func (l buildLog) Write(p []byte) (int, error) {
	if err := l.c.Store.AppendLog(l.id, string(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (l buildLog) Printf(format string, a ...any) { fmt.Fprintf(l, format+"\n", a...) }

func (c *Core) runBuild(parent context.Context, b *model.Build) {
	ctx, cancel := context.WithTimeout(parent, time.Hour)
	defer cancel()
	log := buildLog{c, b.ID}
	b.Status = model.BuildRunning
	if err := c.Store.SetBuild(b); err != nil {
		c.Log.Error("starting build", "error", err)
		return
	}
	err := c.build(ctx, b, log)
	if err == nil {
		err = c.release(ctx, b, log)
	}
	now := time.Now().UTC()
	b.FinishedAt, b.Status = &now, model.BuildSuccess
	if err != nil {
		b.Status = model.BuildFailed
		log.Printf("\nBuild failed: %v", err)
	} else {
		log.Printf("Deployed version %d.", b.Version)
	}
	if err := c.Store.SetBuild(b); err != nil {
		c.Log.Error("finishing build", "error", err)
	}
	if b.Source.Type == model.SourceArchive {
		os.Remove(c.Cfg.Data("uploads", filepath.Base(b.Source.Content)))
	}
	if a, err := c.Store.App(b.App); err == nil {
		if err := c.Store.PruneBuilds(b.App, c.Cfg.BuildHistory, a.DeployedVersion); err != nil {
			c.Log.Error("pruning builds", "error", err)
		}
	}
}

// release makes a finished build the app's deployed version.
func (c *Core) release(ctx context.Context, b *model.Build, log buildLog) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, err := c.App(b.App)
	if err != nil {
		return err
	}
	// The version must be stored before the service spec is built from it.
	b.Status = model.BuildSuccess
	if err := c.Store.SetBuild(b); err != nil {
		return err
	}
	old := *a
	a.DeployedVersion = b.Version
	log.Printf("Updating the service...")
	return c.commitApp(ctx, a, &old)
}

func (c *Core) build(ctx context.Context, b *model.Build, log buildLog) error {
	a, err := c.App(b.App)
	if err != nil {
		return err
	}
	src := b.Source
	if src.Type == model.SourceImage {
		return c.pullImage(ctx, b, src.Content, log)
	}
	dir, err := os.MkdirTemp(c.Cfg.Temp(), "build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	work := filepath.Join(dir, "src")
	if err := os.Mkdir(work, 0o755); err != nil {
		return err
	}

	switch src.Type {
	case model.SourceFile:
		err = os.WriteFile(filepath.Join(work, "Dockerfile"), []byte(src.Content), 0o644)
	case model.SourceArchive:
		log.Printf("Extracting the archive...")
		err = extractArchive(c.Cfg.Data("uploads", filepath.Base(src.Content)), work)
	case model.SourceGit:
		log.Printf("Cloning %s (%s)...", redactURL(a.Git.Repo), a.Git.Branch)
		repo := *a.Git
		if repo.GitHub {
			var token string
			if token, err = c.githubCloneToken(ctx, repo.Repo); err != nil {
				break
			}
			repo.User, repo.PasswordEnc, repo.SSHKeyEnc = "x-access-token", c.Box.Seal(token), ""
		}
		b.GitHash, err = c.clone(ctx, &repo, work, dir, log)
	default:
		err = Invalid("unknown source type %q", src.Type)
	}
	if err != nil {
		return err
	}

	dockerfile := "Dockerfile"
	if src.Type == model.SourceGit {
		dockerfile = or(a.Dockerfile, dockerfile)
	}
	full, err := within(work, dockerfile)
	if err != nil {
		return err
	}

	tag, push, err := c.imageTag(b)
	if err != nil {
		return err
	}
	args := []string{"build", "--progress=plain", "-t", tag, "-f", full}
	if a.EnvInBuild {
		env, err := c.envList(a)
		if err != nil {
			return err
		}
		for _, e := range env {
			args = append(args, "--build-arg", e)
		}
	}
	if b.GitHash != "" {
		args = append(args, "--build-arg", config.GitShaEnv+"="+b.GitHash)
	}
	log.Printf("Building %s...", tag)
	if err := c.Docker.Run(ctx, log, append(args, work)...); err != nil {
		return fmt.Errorf("docker build: %w", err)
	}
	if push {
		log.Printf("Pushing %s...", tag)
		if err := c.Docker.Run(ctx, log, "push", tag); err != nil {
			return fmt.Errorf("docker push: %w", err)
		}
	}
	b.Image, b.Ports = tag, dockerfilePorts(full)
	return nil
}

func (c *Core) pullImage(ctx context.Context, b *model.Build, image string, log buildLog) error {
	if !imageRe.MatchString(image) {
		return Invalid("invalid image name")
	}
	log.Printf("Pulling %s...", image)
	if err := c.Docker.Run(ctx, log, "pull", image); err != nil {
		return fmt.Errorf("docker pull: %w", err)
	}
	b.Image = image
	return nil
}

// within resolves rel inside dir, refusing paths and symlinks that leave it.
func within(dir, rel string) (string, error) {
	rel = filepath.Clean(rel)
	if !filepath.IsLocal(rel) {
		return "", Invalid("%s is outside the project", rel)
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	full, err := filepath.EvalSymlinks(filepath.Join(root, rel))
	if err != nil {
		return "", Invalid("%s not found in the project", rel)
	}
	if r, err := filepath.Rel(root, full); err != nil || !filepath.IsLocal(r) {
		return "", Invalid("%s points outside the project", rel)
	}
	return full, nil
}

const maxExtracted = 4 << 30

// extractArchive unpacks a tar or tar.gz without letting entries escape dir.
func extractArchive(path, dir string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	br := bufio.NewReader(f)
	var r io.Reader = br
	if magic, err := br.Peek(2); err == nil && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return Invalid("bad gzip archive: %v", err)
		}
		r = gz
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(r)
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return Invalid("bad tar archive: %v", err)
		}
		name := filepath.Clean(h.Name)
		if name == "." {
			continue
		}
		if !filepath.IsLocal(name) {
			return Invalid("archive entry %q is outside the project", h.Name)
		}
		if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o755)
		case tar.TypeReg:
			if total += h.Size; total > maxExtracted {
				return Invalid("archive is too large when unpacked")
			}
			var out *os.File
			if out, err = root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, h.FileInfo().Mode().Perm()|0o600); err != nil {
				break
			}
			_, err = io.Copy(out, tr)
			err = errors.Join(err, out.Close())
		case tar.TypeSymlink:
			if filepath.IsAbs(h.Linkname) || !filepath.IsLocal(filepath.Join(filepath.Dir(name), h.Linkname)) {
				return Invalid("archive symlink %q points outside the project", h.Name)
			}
			err = root.Symlink(h.Linkname, name)
		}
		if err != nil {
			return Invalid("extracting %q: %v", h.Name, err)
		}
	}
}

var scpRe = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[^-].*$`)

func validRepo(repo, branch string) error {
	ok := scpRe.MatchString(repo)
	if u, err := url.Parse(repo); err == nil && slices.Contains([]string{"https", "http", "ssh"}, u.Scheme) && u.Host != "" {
		ok = u.User == nil || u.Scheme == "ssh"
	}
	if !ok {
		return Invalid("repository must be an http(s) or ssh URL without embedded credentials")
	}
	if branch == "" || strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, " \n\t") {
		return Invalid("invalid branch name")
	}
	return nil
}

func redactURL(s string) string {
	if u, err := url.Parse(s); err == nil && u.User != nil {
		return u.Redacted()
	}
	return s
}

// clone checks out the branch with submodules and returns the commit hash.
// Credentials are passed through the environment, never in the URL.
func (c *Core) clone(ctx context.Context, g *model.GitRepo, work, scratch string, log io.Writer) (string, error) {
	password, err := c.Box.Open(g.PasswordEnc)
	if err != nil {
		return "", err
	}
	key, err := c.Box.Open(g.SSHKeyEnc)
	if err != nil {
		return "", err
	}
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=http:https:ssh")
	ssh := "ssh -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=" + filepath.Join(scratch, "known_hosts")
	if key != "" {
		keyFile := filepath.Join(scratch, "key")
		if err := os.WriteFile(keyFile, []byte(key), 0o600); err != nil {
			return "", err
		}
		ssh += " -i " + keyFile + " -o IdentitiesOnly=yes"
	}
	env = append(env, "GIT_SSH_COMMAND="+ssh)
	var pre []string
	if password != "" {
		askpass := filepath.Join(scratch, "askpass")
		script := "#!/bin/sh\ncase \"$1\" in Username*) printf '%s' \"$SD_GIT_USER\";; *) printf '%s' \"$SD_GIT_PASSWORD\";; esac\n"
		if g.GitHub {
			// A submodule on another host must not be handed the token.
			script = "#!/bin/sh\ncase \"$1\" in *\"//github.com'\"*|*\"@github.com'\"*) ;; *) exit 1;; esac\n" + strings.TrimPrefix(script, "#!/bin/sh\n")
		}
		if err := os.WriteFile(askpass, []byte(script), 0o700); err != nil {
			return "", err
		}
		env = append(env, "GIT_ASKPASS="+askpass, "SD_GIT_USER="+or(g.User, "git"), "SD_GIT_PASSWORD="+password)
		pre = []string{"-c", "credential.helper="}
	}
	git := func(out io.Writer, args ...string) error {
		cmd := exec.CommandContext(ctx, "git", append(slices.Clone(pre), args...)...)
		cmd.Env, cmd.Stdout, cmd.Stderr = env, out, log
		return cmd.Run()
	}
	if err := git(log, "clone", "--depth=1", "--recurse-submodules", "--shallow-submodules", "--branch", g.Branch, "--", g.Repo, work); err != nil {
		return "", fmt.Errorf("git clone: %w", err)
	}
	var hash strings.Builder
	if err := git(&hash, "-C", work, "rev-parse", "HEAD"); err != nil {
		return "", fmt.Errorf("git rev-parse: %w", err)
	}
	return strings.TrimSpace(hash.String()), nil
}
