# sraakdock: base version plan

A Docker Swarm PaaS modelled on CapRover, written in Go with its own API and dashboard. Scope is recorded in [FEATURES.md](FEATURES.md).

## Ground rules

- **Fresh installs only.** No CapRover data format, API or CLI compatibility.
- **Nothing calls home.**
- **CapRover is the behaviour reference**, not the code structure. Each milestone starts by reading the matching CapRover module.
- **`captain-definition` files are still accepted** (`dockerfilePath`, `dockerfileLines`, `imageName`), so existing projects deploy unchanged. `templateId` is deferred with language presets.
- **Attribution.** CapRover is Apache-2.0; we keep a `NOTICE` for anything derived from it (nginx templates, certbot handling).

## Architecture

```
browser / CI / git webhook
          |
   nginx service  <--- generated config, certificates (certbot service)
      |       |
      |    sraakdock service (Go): API, embedded dashboard, build queue, SQLite
      |       |
      |    Docker Engine / Swarm API
      |       |
     app services on manager and worker nodes <--- images from a registry
```

| Concern | Choice |
|---|---|
| Language | Go 1.25 |
| HTTP | standard library `net/http` router |
| API | REST under `/api/v1`, described in an OpenAPI file; dashboard types generated from it |
| State | SQLite via `modernc.org/sqlite` (no cgo), versioned migrations |
| Docker | official Go client |
| Git | the `git` binary (SSH keys, submodules) |
| Proxy and TLS | nginx and certbot services, as in CapRover |
| Config generation | `text/template`, user-editable, validated with `nginx -t` before reload |
| Sessions | server-side, revocable tokens; TOTP second factor |
| Secrets at rest | AES-GCM, key held in a Docker secret |
| Dashboard | React, TypeScript, Vite, Tailwind with shadcn/ui, TanStack Query, react-i18next; embedded with `go:embed` |

Where it deliberately differs from CapRover:

- Locks are **per app**, not one global lock that rejects every concurrent change with HTTP 429.
- The build queue and build history are **stored in SQLite**, so they survive a restart.
- A failed nginx config is **rolled back** to the last good one.

### Layout

```
cmd/sraakdock/        server entry point and admin subcommands (install, reset-otp)
internal/api/         handlers, auth, OpenAPI
internal/store/       SQLite, migrations
internal/docker/      Swarm, services, images
internal/apps/        app model and lifecycle
internal/build/       queue, sources (image, Dockerfile, tarball, git)
internal/proxy/       nginx templates and reload
internal/certs/       certbot
internal/cluster/     nodes over SSH
internal/registry/    external and self-hosted registries
internal/system/      disk usage and cleanup, health
web/                  dashboard
```

## Milestones

Each one includes its API, its dashboard screens and its tests, and ends with something you can try.

| # | Milestone | Contents (feature numbers) | Done when |
|---|---|---|---|
| M0 | Skeleton | Go module, SQLite and migrations, config, dashboard shell with light/dark and i18n, CI | The binary serves an empty dashboard |
| M1 | Install and sign in | Bootstrap of Swarm, network, nginx (1); login, back-off, password change (2); 2FA (32) | A fresh server installs with one command and you can log in |
| M2 | Apps | Create, configure, rename, delete (3, 4); projects and tags (16); deploy from image | An image deployed from the dashboard is reachable on its subdomain over HTTP |
| M3 | Builds | Dockerfile, captain-definition, tarball (5); queue, logs, versions, rollback (6); app logs and health (9) | Upload a project, watch it build, roll it back |
| M4 | Domains and HTTPS | Root domain, Let's Encrypt, renewal (7); custom domains, force HTTPS, WebSocket (8); basic auth (17); redirects (18); nginx templates (19); DNS challenge and wildcards (22) | Real certificates issued on a test domain |
| M5 | Delivery | Git webhooks (11); deploy tokens (12); external registries (24); service override (20) | A `git push` redeploys a private repo |
| M6 | Cluster | Self-hosted registry (25); add and list nodes over SSH (23) | An app runs replicas on two servers |
| M7 | Housekeeping | Disk cleanup (27), disk usage (28), demo mode, port overrides, install docs, release image | Base version tagged |

## Testing

- Unit tests for templates, validation, store and queue.
- Integration tests against a real Docker daemon in CI.
- End-to-end checks on a real server, using Let's Encrypt **staging** until the certificate flow works.

What you'll need to provide:

- **By M4:** a Linux test server and a domain with a wildcard DNS record.
- **By M6:** a second server.

## Later

Backup and restore, one-click apps, Compose import, language presets, NetData, GoAccess, self-update, alerts, and then your new features.

One choice to make early even though the feature is deferred: backup is easiest if all state stays under one data directory, so the plan keeps it that way (`/sraakdock/data`).

## Defaults you can change

- Dashboard address: `dock.<your-root-domain>` (CapRover uses `captain.`).
- Docker names: `sraakdock-nginx`, `sraakdock-certbot`, `sraakdock-registry`.
- Module path: `github.com/sraakdock/sraakdock`.
