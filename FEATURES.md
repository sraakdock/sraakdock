# CapRover feature inventory

Source: `caprover/caprover` @ c338efd (2026-12-29), `caprover-frontend` @ e490f3c, plus `caprover-cli` and `one-click-apps`.
The backend is about 21,500 lines of TypeScript; the dashboard about 23,000 lines of React/TypeScript.

Decision column: **core** = included unless you strike it, everything else records your decision.

## A. Core platform

| # | Feature | What it does | Decision |
|---|---------|--------------|----------|
| 1 | Installer and bootstrap | One `docker run` initialises Swarm, the overlay network, nginx, certbot and the control service; preflight checks | core |
| 2 | Login and sessions | Single admin password, JWT token and cookie, back-off after failed logins, password change | core |
| 3 | App management | Create, list, update, rename, delete (single and bulk), description, instance count, stateful apps, not-exposed (internal) apps | core |
| 4 | App configuration | Env vars, volumes and bind mounts, port mapping (TCP/UDP, ingress/host), container HTTP port, node placement | core |
| 5 | Deploy: image, Dockerfile, captain-definition | Image name, pasted Dockerfile or captain-definition, uploaded tarball | core |
| 6 | Builds, versions, rollback | Build queue, BuildKit, build logs, version history, redeploy an old version, git SHA env var | core |
| 7 | Root domain and HTTPS | Change root domain, Let's Encrypt for dashboard and apps, force HTTPS, automatic renewal, orphaned cert cleanup | core |
| 8 | Per-app routing | App subdomain, custom domains with SSL, force HTTPS, WebSocket toggle | core |
| 9 | App logs and runtime health | Log viewer with search, instance counts, task history and errors | core |
| 10 | CapRover API v2 | Same routes and response shapes, so the existing dashboard and CLI work | **changed**: new API |

## B. Deployment extras

| # | Feature | What it does | Decision |
|---|---------|--------------|----------|
| 11 | Git push-to-deploy | Webhook from GitHub/GitLab/Bitbucket; HTTPS credentials or SSH key; submodules | include |
| 12 | App deploy tokens | Per-app token so CI can deploy without the admin password | include |
| 13 | Language templates | `templateId` shortcuts for node, php, python-django, ruby-rack | later |
| 14 | One-click apps | Template catalogue (databases, WordPress, etc.), third-party repositories, progress tracking | later |
| 15 | Docker Compose import | Simplified Compose file turned into apps, with warnings for ignored fields | later |
| 16 | Projects and tags | Group apps into (nested) projects, tag them | include |

## C. Routing and advanced app settings

| # | Feature | What it does | Decision |
|---|---------|--------------|----------|
| 17 | HTTP basic auth per app | Password-protect an app at nginx | include |
| 18 | Domain redirects | Redirect an app's domains to one, with 301 or 302 | include |
| 19 | Custom nginx templates | Edit per-app, root and base nginx config (EJS templates today) | include (Go templates) |
| 20 | Service update override | YAML merged into the Docker service spec (capabilities, limits, etc.) | include |
| 21 | Pre-deploy function | User-written JavaScript that can modify the service before deploy | skip |
| 22 | Custom certbot commands | DNS challenge and wildcard certificates | include |

## D. Cluster, registry, operations

| # | Feature | What it does | Decision |
|---|---------|--------------|----------|
| 23 | Multi-node cluster | Add worker and manager nodes over SSH, list nodes | include |
| 24 | Docker registries | External registries, default push registry | include |
| 25 | Self-hosted registry | CapRover runs its own registry with SSL and auth | include |
| 26 | Backup and restore | Tar of config, certs and registry; restore including node re-mapping | later |
| 27 | Disk cleanup | Remove unused images, manually or on a schedule | include |
| 28 | Disk usage monitoring | Usage view and low-space warnings | include |
| 29 | NetData monitoring | Server metrics through an embedded NetData, with alert settings | later |
| 30 | GoAccess statistics | Traffic reports from nginx logs, per app, with IP anonymisation option | later |
| 31 | Self-update | Check for new versions and upgrade from the dashboard | later |

## E. Security extras and alerts

In CapRover these two need a paid CapRover Pro subscription and call `pro.caprover.com`, so a clone has to implement them itself.

| # | Feature | What it does | Decision |
|---|---------|--------------|----------|
| 32 | Two-factor login (TOTP) | One-time code at login | include |
| 33 | Alerts | Email on login, build success or failure, low disk | later |

## F. Interface and tooling

| # | Feature | What it does | Decision |
|---|---------|--------------|----------|
| 34 | Web dashboard | The React app (16 languages) | **changed**: new React dashboard, English with i18n |
| 35 | Themes | Built-in light/dark themes and a custom theme editor | light and dark only |
| 36 | CLI | `serversetup`, `login`, `logout`, `list`, `deploy`, `api` | skip |
| 37 | Existing install migration | Take over a running CapRover server using its `/captain/data` | skip (fresh installs only) |

## G. Calls home to CapRover's servers

These exist in CapRover today. The proposal is to drop all of them: usage analytics, remote feature flags, and the Pro API.

| # | Feature | Decision |
|---|---------|----------|
| 38 | Analytics, remote feature flags, Pro API | drop all |

Also small and included with their parent feature: demo (read-only) mode, `config-override.json`, host port overrides, gzip defaults, health check endpoint, the OTP reset script.
