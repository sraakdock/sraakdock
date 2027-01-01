<img src="web/public/favicon.svg" width="72" alt="sraakdock logo">

# sraakdock

Deploy containers to your own servers. A Docker Swarm platform modelled on
CapRover, written in Go with a React dashboard.

## Install

You need a Linux server with Docker (with buildx) and ports 80, 443 and 3000
open, and a domain with `A` records for both `example.com` and `*.example.com`
pointing at **that one server**.

```sh
git clone https://github.com/sraakdock/sraakdock && cd sraakdock
docker pull ghcr.io/sraakdock/sraakdock:latest
docker tag ghcr.io/sraakdock/sraakdock:latest sraakdock:0.1.0
docker run --rm --network host \
  -v /var/run/docker.sock:/var/run/docker.sock -v /sraakdock:/sraakdock \
  sraakdock:0.1.0 install
```

The image is built for `amd64` and `arm64` from every commit on `main` that
passes the tests, tagged `latest` and with the full commit hash. To build it yourself, replace the `pull` and `tag` lines with
`docker build -t sraakdock:0.1.0 .`

The installer prints a setup link such as `http://SERVER-IP:3000/#setup=CODE`.

1. Open it and enter your domains. sraakdock checks that they reach the server,
   gets a certificate and restarts without port 3000.
2. You are moved to the dashboard over HTTPS, where you set the admin password.

The code in the link stops anyone else from claiming the server. If you lose it:

```sh
docker exec $(docker ps -qf name=sraakdock.1) sraakdock setup-link
```

Flags: `--setup-port`, `--http-port`, `--https-port`, `--ip`, `--acme-staging`.

## Use

- **Deploy:** upload a `.tar.gz`, connect a git repository, name an image, or
  paste a Dockerfile. Uploads and repositories are built from the `Dockerfile`
  at their root.
- **From CI:** enable the app's deploy token, then
  `curl -H "X-Sraakdock-App-Token: $TOKEN" -F file=@app.tgz https://dock.example.com/api/v1/apps/APP/deploy`
- **More servers:** on the Cluster page, enable the self-hosted registry (or add
  an external one), install Docker on the new server, then use **Add server**:
  authorize the public key it shows on that server, or paste a private key. Open 2377/tcp, 7946/tcp+udp and 4789/udp between the servers.
- **Resources:** the System page charts CPU, memory, disk and network for one
  server or all of them. A small `sraakdock-agent` container on every server
  reports every two seconds through Docker's logs; a few minutes of history are
  kept in memory.
- **Registry:** the self-hosted registry answers at `registry.<root-domain>` on
  port 443. Under **Storage settings** it can keep images in Amazon S3 or a
  compatible service instead of the server's disk; existing images are copied.
- **API:** described in [internal/api/openapi.yaml](internal/api/openapi.yaml).

## Databases

On the **Databases** tab, press **Create database** and pick PostgreSQL (15 to
19) or Redis (7 or 8). On a PostgreSQL server you then add databases and users;
each database belongs to one user, and only that user can connect to it. A
PostgreSQL server can also run **PgBouncer**, reached at `pool-<name>:6432`,
with the same databases and users.

In a cluster you choose which server runs each database. A PostgreSQL server can
have a **read replica** on another one, reached at `replica-<name>:5432`. A Redis
server can hold several databases, each with its own user, which can select no
other. Database 0 belongs to the default user, and every database user can read
it.

Give an app the connection string as a secret variable. Databases are reachable
only from apps, not from the internet. Deleting a server deletes its data, and
there are no backups.

## Operate

```sh
docker service logs -f sraakdock                      # logs
docker exec $(docker ps -qf name=sraakdock.1) sraakdock reset-password
docker exec $(docker ps -qf name=sraakdock.1) sraakdock reset-otp
docker service update --env-add SRAAKDOCK_DEMO_ADMIN_IP=1.2.3.4 sraakdock # read-only demo
```

### Upgrade

On the main server, as root, in your checkout of this repository:

```bash
./scripts/upgrade.sh
```

It downloads the published image, backs up sraakdock's data to
`/root/sraakdock-backups` and restarts only sraakdock. Apps and databases keep
running. Add `--build` to build your checkout instead, or set
`SRAAKDOCK_IMAGE=ghcr.io/sraakdock/sraakdock:<commit hash>` for one commit. **Check for updates** on the
System page tells you when there is a newer image. To go back to the version before:

```bash
./scripts/rollback.sh
```

Add the backup file that the upgrade printed to restore sraakdock's database too.
The backup leaves out registry images, app volumes and database contents.

State lives in `/sraakdock/data`. The encryption key is the Docker secret
`sraakdock-key`, held by the swarm, so copying the directory alone does not
recover saved passwords. **There is no backup and restore yet.**

Image names, ports and limits can be overridden in
`/sraakdock/data/config-override.json` (see `internal/config`).

## Deploy from GitHub

Enable HTTPS on the dashboard, then press **Connect GitHub** on the System page.
GitHub creates an app owned by you with read access to the repositories you
choose. In an app's Deployment tab, pick a repository and branch; every push to
that branch builds and deploys it. Changing the dashboard domain breaks the
connection: disconnect, delete the app on GitHub and connect again.

## Import a stack

**Create app > Import from GitHub** reads `sd.yaml` at the root of a connected
repository and creates its databases and one app per service.

```yaml
version: 1
name: demo                      # the default prefix
builds:
  app: { dockerfile: Dockerfile }
databases:
  db: { type: postgres, version: "16" }   # or redis; a new or existing server
secrets:
  session: {}                   # generated; { type: ed25519 } gives .seed and .public
inputs:
  SMTP_HOST: { required: true } # asked for; also: default, secret
services:
  web:
    build: app                  # or image: nginx:alpine
    command: [web]              # arguments, as in compose
    port: 8080
    public: true                # or false (the default), or optional
    env:
      DATABASE_URL: ${db.url}
      PUBLIC_URL: ${web.publicUrl}
      SESSION_KEY: ${secrets.session}
      SMTP_HOST: ${inputs.SMTP_HOST}
    volumes: { data: /data }
```

- References: `${service.url}`, `.host`, `.publicUrl`; `${db.url}`, `.host`.
  Write `$$` for a dollar sign.
- A PostgreSQL database can have several logins, each able to create schemas:
  `database: demo`, `roles: { api: {}, admin: { memberOf: [api] } }`, used as
  `${db.url.api}`. A role may set `createRole` or `superuser`; a superuser on an
  existing server has to be allowed in the dashboard.
- Services missing a required input are created but not deployed.
- The apps are ordinary apps afterwards, and those that are built redeploy on
  each push. Later changes to `sd.yaml` are not applied.

## Dynamic domains

For apps that serve their customers' domains. On the app's **HTTP** tab, enable
**Dynamic domains** and give a path the app serves, such as `/domains`, and an
interval (`60s`, `10m`, `1h`, `1d`). The path returns a JSON array:

    ["shop.example.com", "store.example.org"]

sraakdock asks the app directly inside the Docker network. A listed domain gets
a certificate once it points to the server; one no longer listed is removed. If
a fetch fails, the last list stays. The path is also reachable through the app's
public domains, so make it answer only requests whose `Host` starts with `sd-`.

## Limits

- Apps built on the server stay on it unless a push registry is set.
- Disk usage and image cleanup cover the main server only.
- Apps with volumes are pinned to one server; their volumes are not copied.

Not yet included: backup and restore, one-click apps, Compose import, language
presets, NetData, GoAccess, self-update and alerts.

## Develop

```sh
cd web && npm ci && npm run build && cd .. && go test ./...
cd web && SRAAKDOCK_URL=https://dock.example.com npm run dev   # dashboard only
```

After adding text to the dashboard run `npm run locales`. After changing a route
update `openapi.yaml` (a test checks it). `test/e2e.py` exercises a real
installation; read its header first, it creates and deletes apps.
