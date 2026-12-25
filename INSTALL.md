# Install and run Knock

Knock builds a Svelte dashboard into a Go binary and stores captured DNS, HTTP, and SMTP events in PostgreSQL. Choose one setup path:

| Path | Best for | Host prerequisites |
| --- | --- | --- |
| [VPS installer](#direct-vps-installation) | A public Debian or Ubuntu server | Fresh amd64 or arm64 VPS with systemd, root access, public IPv4 and/or IPv6, delegated domain, internet access |
| [Docker Compose](#public-compose-deployment) | A public container deployment | Docker with the Compose plugin, public IPv4 and/or IPv6, and a delegated domain |
| [Build from source](#build-from-source) | Development or a manually managed service | Go 1.27.2+, Node.js 26.11.1+ with npm 12.2.0+, PostgreSQL |

The VPS installer uses the shipped `ui/dist` files by default, skipping Node.js, npm, and UI dependency downloads. It checks official release metadata and installs the latest stable Go toolchain in `toolchains/`, verifying the archive SHA-256 checksum. With `--build-ui`, it reuses Node.js/npm on the installer’s `PATH` or cached toolchains when they meet the minimum versions in `ui/package.json`. If no compatible pair is available, it installs a managed Node.js toolchain with bundled npm, verifies the archive checksum, and updates that npm only if it is below the required version. Cached Go toolchains are reused when they match the selected release. The Compose build uses the toolchains in [Dockerfile](Dockerfile). You do not need to install Go or Node.js separately for either path. The Go module dependencies, including the local `third_party/go-smtp` fork, and, when rebuilding the UI, UI packages are fetched during the build. The server needs PostgreSQL at runtime; the installer and Compose configurations provide it.

The Go test files are kept in the local development checkout. In a fresh GitHub checkout, `go test ./...` checks that the packages build and reports `[no test files]`.

## Public network and domain preparation

1. Use one or more registrable apex domains you control, such as `example.com`. Set `KNOCK_DOMAINS` to a comma-separated list of apex domains. A subdomain such as `dev.example.com` is not an apex for this setting. Domains listed as private suffixes are accepted when they are registrable apexes, but you still need control of their DNS delegation; for example, `cloudfunctions.net` is Google's domain. The `.test` suffix works only in HTTP-only development mode.
2. At your registrar, create A and/or AAAA address or glue records for `ns1.<apex>` pointing to the VPS public IPv4 and/or IPv6 addresses, then delegate the apex to `ns1.<apex>`. Do this for each configured domain. Confirm public delegation before installation. The server must answer its own DNS-01 challenges to obtain certificates; public HTTPS and SMTP listeners start only after initial certificate issuance succeeds.
3. Allow inbound UDP and TCP 53; TCP 80, 443, 25, 465, 587, and 2525; and the configured dashboard TCP port (8080 by default) over each address family you use. Avoid other services occupying those ports. Restrict dashboard access at the network boundary as appropriate for your users.

The dashboard and API use `https://<first-configured-apex>:8080/` by default. Set `KNOCK_DASHBOARD_DOMAIN` to choose a separate hostname. See [dashboard isolation and external certificates](#dashboard-isolation-and-external-certificates). Ports 80 and 443 serve [public websites on base domains](#public-websites-on-base-domains) and capture HTTP callbacks, including paths beginning `/api/`. A zone is one label below an apex, for example `probe.example.com`. Create it in **Domains & zones** after signing in, then send probes to that hostname. DNS and plain HTTP can capture deeper names. The wildcard certificate covers the zone hostname but not deeper hostnames such as `x.probe.example.com`, so normal TLS clients reject those deeper names.

## Automatic capacity

Knock sizes the ceilings for public HTTP/HTTPS, SMTP, DNS TCP and UDP, dashboard connections and API requests, and public site requests at startup. It uses Go's effective CPU parallelism and, on Linux, the process file-descriptor limit, system memory, and detected cgroup v2 memory limits. Go accounts for CPU affinity and, by default on Linux, container CPU quotas. Knock opens more admission slots when demand exceeds the active limit and the host has headroom. It reduces the active limits during quiet periods or when it detects sustained CPU or memory pressure. Active connections and requests can finish after a reduction.

### Capture capacity

Knock starts with up to eight concurrent capture slots. Automatic capture mode grows when demand exceeds the current limit and captures are consistently fast. It backs off when operations stall, fail, or slow down, or when the host is under pressure. Capture timing includes storage and rule processing. The default capture ceiling is twice Go's effective CPU parallelism, bounded between 8 and 32. For example, 4, 8, and 16 CPUs give ceilings of 8, 16, and 32 slots.

Use `KNOCK_CAPTURE_CONCURRENCY=auto:48` for an adaptive limit with a ceiling of 48, or `KNOCK_CAPTURE_CONCURRENCY=48` for a fixed limit. Both forms accept whole numbers from 1 to 64. Leave the setting empty or use `auto` for the default ceiling. The PostgreSQL pool opens connections on demand up to the sum of the capture and dashboard API ceilings, plus two for health checks and interaction retention. Size any override against the database's available connections, CPU, and write latency, especially if PostgreSQL is shared or runs on a different host. The startup log reports the ceilings and pool limits. The `capture storage is busy; operations skipped` warning reports the active capture limit and total skips.

On a direct VPS installation, add the setting to `.env.vps` and run `sudo ./install-vps.sh --restart-only`. With Compose, set it in the private environment file and recreate the app container. For a manually managed binary, set it in the service environment and restart it.

## Rule match alerts

Create a webhook for a private channel whose members should see the alerts. Copy the URL from [Slack Incoming Webhooks](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/) or [Discord Integrations](https://support.discord.com/hc/en-us/articles/228383668-Intro-to-Webhooks).

- Set `KNOCK_RULE_WEBHOOK_URL` to the webhook URL.
- Set `KNOCK_RULE_WEBHOOK_IDS` to the comma-separated IDs of the rules to alert on, for example `12,34`. An authenticated rule manager can find each rule's `id` in `GET /api/rules?zone_id=<zoneID>`.

On a direct VPS installation, edit `.env.vps` privately and run `sudo ./install-vps.sh --restart-only`. With Compose, put both settings in the private environment file and recreate the app container. For a manually managed binary, set both in the service environment and restart it.

Leave both values empty to disable alerts. Treat the URL as a secret. Alerts are best effort. A full queue skips new alerts, failed requests are logged without retries, and restarting discards queued alerts. Rule matches remain available in the dashboard.

## Direct VPS installation

Use a fresh Debian or Ubuntu VPS with systemd as PID 1. Install Git so you can clone the repository. The installer supports `amd64` and `arm64` and requires root access and outbound package and download access.

```sh
sudo apt-get update
sudo apt-get install -y git
git clone https://github.com/Aftab700/knock.git
cd knock
sudo ./install-vps.sh
```

The dashboard's built files are tracked in `ui/dist` and embedded by default. To rebuild the UI from source, installing Node.js/npm only when compatible tools are unavailable, run:

```sh
sudo ./install-vps.sh --build-ui
```

This option also works with `--rebuild-only` and `--rebuild-and-restart`. Go tests and the Go binary build run in both cases. When using shipped assets, the installer checks for a nonempty `ui/dist/index.html` and JavaScript assets before proceeding; it does not verify that the bundle matches `ui/src`. Ship the complete, current `ui/dist` directory with each release. If you changed UI source or dependencies, rebuild and commit the assets before installation, or supply `--build-ui` to rebuild on the VPS. Node.js and npm are build tools, not server runtime dependencies.

Run from the checkout that will remain installed, or pass its absolute path: `sudo ./install-vps.sh /path/to/knock`. Keep that path in place while `knock.service` uses it. On first run, the installer prompts on the terminal for apex domains, public IPv4 and IPv6 addresses, ACME email, and initial administrator credentials. Enter at least one public address; leave an address blank when that family is unavailable. Run `./install-vps.sh --help` for the supported inputs. For an unattended first install, provide `KNOCK_DOMAINS`, at least one of `KNOCK_PUBLIC_IP` or `KNOCK_PUBLIC_IPV6`, `KNOCK_ACME_EMAIL`, `KNOCK_ADMIN_USERNAME`, and `KNOCK_ADMIN_PASSWORD` as environment variables to the root process; `KNOCK_DASHBOARD_PORT`, `KNOCK_DASHBOARD_DOMAIN`, `KNOCK_DASHBOARD_CERT_FILE`, and `KNOCK_DASHBOARD_KEY_FILE` are optional. The interactive installer also offers a dashboard hostname and certificate paths; prepare external certificates before running it. Use a secret delivery method that does not put the password in shell history or logs.

You can also supply first-install values as command-line arguments. For example, with the administrator password already stored in a private, single-line file:

```sh
sudo ./install-vps.sh --non-interactive \
  --domains example.com,example.net \
  --public-ip 203.0.113.10 \
  --acme-email admin@example.com \
  --admin-username admin \
  --admin-password-file /root/knock-admin-password \
  --dashboard-domain admin.example.com \
  --dashboard-port 8080
```

Additional options are `--public-ipv6`, `--dashboard-cert-file`, and `--dashboard-key-file`. `--admin-password` accepts the password directly, exposing it to command history and process argument listings; prefer the password file or existing environment-variable input. Value options accept `--option VALUE` and `--option=VALUE`, and override corresponding environment variables on first installation. Use `--source-dir PATH` or the existing positional path to select the checkout. Omitted values still prompt interactively; `--non-interactive` disables all prompts and fails when a required value is missing. Optional settings use their defaults. Configuration flags are rejected when `.env.vps` already exists so they cannot silently replace stored settings; use `sudoedit .env.vps` to change them.

The administrator username uses 1–64 lowercase letters, digits, periods, or hyphens. The password must be 12–72 bytes and contain an uppercase letter, a lowercase letter, and a punctuation or symbol character. The installer checks IP syntax and the full password rule before building, then uses the application’s public-suffix validator to reject non-public domains and subdomains supplied as apexes before configuring PostgreSQL or replacing the service. Invalid inputs stop installation with an error; correct them and rerun. These checks do not verify public DNS delegation or network reachability. The initial username and password create the first administrator. Changing them in the environment later does not change that account; use the dashboard to change its password.

The installer performs these steps:

1. Installs Debian packages: `acl`, `ca-certificates`, `curl`, `git`, `iproute2`, `openssl`, `passwd`, `postgresql-common`, `python3-minimal`, `tar`, and `xz-utils`.
2. Frees port 53 if the standard `systemd-resolved` loopback stub is using it. If a custom resolver or another service owns a listener port, resolve that conflict before retrying.
3. Downloads and verifies the latest stable Go, configures the official PostgreSQL APT repository, installs the latest stable PostgreSQL on fresh hosts (currently 18), runs `go test ./...`, and builds the Go binary using the shipped UI. With `--build-ui`, it reuses compatible Node.js/npm or installs the required tools, runs `npm ci`, and rebuilds the UI before testing and building Go. A failed build leaves the existing app running.
4. Creates the `knock_vps` PostgreSQL role and database, a `knock` system account, a root-owned `.env.vps`, a writable `certs/` directory, and `knock.service`. It installs the binary as `knock` in the checkout and enables the service at boot.
5. Adds listener rules to active UFW or firewalld configurations. It refuses to change unmanaged nftables or iptables input rules; add the required ports to those rules yourself before retrying. Provider firewalls are separate.
6. Starts the service and waits for a healthy HTTPS dashboard and all public listeners. Initial ACME issuance needs working public DNS delegation and can take time.

The service uses the checkout for the binary and `.env.vps`; ACME certificate state is stored in `certs/`. The generated `.env.vps` includes the database password and administrator bootstrap password. Keep it private and out of commits, tickets, and logs. For status and diagnosis:

```sh
sudo systemctl status knock.service
sudo journalctl -u knock.service -n 100 --no-pager
```

Open `https://<dashboard-domain>:8080/` (or your selected dashboard port) and sign in. To update, pull new code in the **same checkout** and run `sudo ./install-vps.sh` again. It builds and tests a new release before stopping the service, then reuses `.env.vps`, `certs/`, and the PostgreSQL database. Existing PostgreSQL clusters receive available package updates within their existing major versions; database major upgrades require a separately planned migration. It does not overwrite stored credentials. Back up the database and `certs/` before moving hosts or making major changes.

For an existing installation, choose a maintenance action to skip host package updates, resolver changes, PostgreSQL provisioning, service-unit changes, and firewall setup:

```sh
sudo ./install-vps.sh --rebuild-only
sudo ./install-vps.sh --restart-only
sudo ./install-vps.sh --rebuild-and-restart
```

`--rebuild-only` uses the shipped UI, runs Go tests, builds the Go binary, and atomically replaces the installed binary while the running service continues using its previous binary. The new binary takes effect on the next restart. `--restart-only` restarts the installed service and waits for dashboard health and all public listeners; it requires no build toolchains or dependency downloads. `--rebuild-and-restart` builds and tests before replacing the binary, restarts the service, and checks readiness. Failed builds leave the installed binary and service untouched. These modes require the existing service, `.env.vps`, and binary in the same checkout, and reuse its database and certificate storage. They do not require administrator bootstrap credentials after the first startup. `--rebuild` and `--restart` are aliases for the corresponding single-action modes; choose one action switch per invocation. Running without an action switch retains the full installation/update behavior. Restarting the application applies any pending startup database migrations as usual.

## Public Compose deployment

Install Docker Engine with the Compose plugin. The [Compose file](docker-compose.yml) builds the Go/UI image and starts PostgreSQL 18 in a separate service. From the repository root:

```sh
cp .env.example .env
# Edit .env with your own values, then:
docker compose up --build -d
docker compose ps
docker compose logs app
```

Set `POSTGRES_PASSWORD` and the matching password in `DATABASE_URL`. Keep the URL host as `db` and database/user as `knock` for this Compose file. Percent-encode reserved characters in a URL password. Set `KNOCK_DOMAINS`, at least one of `KNOCK_PUBLIC_IP` (IPv4) or `KNOCK_PUBLIC_IPV6` (IPv6), `KNOCK_ACME_EMAIL`, and the initial administrator credentials. The public network and DNS preparation above applies. The Compose file publishes protocol and dashboard ports on IPv4 and IPv6. IPv6 access requires working host connectivity and Docker networking. PostgreSQL and certificate state persist in `postgres_data` and `cert_data` volumes. Stop without deleting those volumes using `docker compose down`. To update after pulling code, run `docker compose up --build -d` again.

Existing Compose databases created with PostgreSQL 17 must set `KNOCK_POSTGRES_VERSION=17` in their private environment file before rebuilding. Keep that setting until the data has been migrated to PostgreSQL 18 using `pg_upgrade` or dump/restore. The Compose file sets `PGDATA` to preserve the existing volume layout.

## Build from source

Install Go 1.27.2+, Node.js 26.11.1+ with npm 12.2.0+, Make, and a reachable PostgreSQL server. Build from the repository root:

```sh
npm --prefix ui ci
make build
```

`make build` runs the UI build first, because `main.go` embeds `ui/dist`, then writes `./knock`. `make test` also rebuilds the UI before running Go tests. For a new local PostgreSQL installation, create a role and database (these commands prompt for the role password):

```sh
sudo -u postgres createuser --pwprompt knock
sudo -u postgres createdb --owner=knock knock
```

Copy `.env.example` to the ignored `.env` file, change `DATABASE_URL` to use `127.0.0.1` instead of `db`, and enter the role password in URL-encoded form. Set `KNOCK_DOMAINS`, at least one of `KNOCK_PUBLIC_IP` (IPv4) or `KNOCK_PUBLIC_IPV6` (IPv6), `KNOCK_ADMIN_USERNAME`, and `KNOCK_ADMIN_PASSWORD`. Set `KNOCK_ACME_EMAIL` for public TLS, or add `KNOCK_DEV_HTTP_ONLY=1` for a local `.test` domain. `POSTGRES_PASSWORD` in the example is used by Compose and has no effect on a manually started binary. Optional runtime variables are `KNOCK_DASHBOARD_PORT` (default 8080), `KNOCK_CERT_STORAGE` (default `./certs`), and the dashboard hostname/certificate settings described below. The binary does **not** automatically read `.env` files. Source the trusted, shell-compatible file to export its values, then run the binary:

```sh
set -a
. ./.env
set +a
./knock
```

PostgreSQL migrations run at startup. The single Administrator is created only if the database has no administrator yet. Its role cannot be assigned, revoked, or transferred through the dashboard or API. On upgrade, an installation with multiple administrators retains the earliest-created administrator (lowest user ID breaks creation-time ties); other accounts keep their profiles, Create zones permission, and explicit zone memberships but lose administrator access.

On Linux, the process needs permission to bind ports 53 and 80, and its certificate directory must be writable. The VPS service supplies `CAP_NET_BIND_SERVICE`; a manual service must arrange equivalent permission. For example, install the `libcap2-bin` package and run `sudo setcap cap_net_bind_service=+ep ./knock` after each build. In development mode the process binds DNS 53, HTTP callbacks 80, and the dashboard port, but skips HTTPS and SMTP. Public mode also binds 443 and all SMTP ports after certificate issuance. Use the installer or Compose setup above if you do not need to manage these host permissions and PostgreSQL yourself.

## Public websites on base domains

Every registered base domain gets an embedded welcome page on HTTP and HTTPS. For a custom site, create `sites/example.com/index.html` under the Knock working directory. On an installer-managed VPS, that is the installed checkout. Place CSS, images, and other public files alongside `index.html` or in subdirectories. For example, `sites/example.com/assets/site.css` is available at `https://example.com/assets/site.css`. A directory URL ending in `/` serves its `index.html` when present. A missing homepage uses the embedded page, and missing assets return HTTP 404.

Use lowercase domain names for folder names and give the `knock` service account read access to the files and traversal access to the directories. Changes take effect on the next request. Direct installs can set `KNOCK_SITE_DIR` to a different site directory. Restart Knock after changing that environment variable. The Compose file mounts the checkout's `sites/` directory read-only, so create it on the host before starting the stack and make the files readable to the container user.

Site requests use `GET` or `HEAD` on the exact base hostname and bypass capture storage. Subdomains, `/api` and `/api/` paths, and other HTTP methods continue through callback handling. Only put files intended for public access in a site directory.

## Dashboard isolation and external certificates

`KNOCK_DOMAINS` lists payload apexes. `KNOCK_DASHBOARD_DOMAIN` selects exactly one dashboard hostname, without a scheme, port, wildcard, or path. When unset, it defaults to the first entry in `KNOCK_DOMAINS`; domains added later through the API do not change that default. For example:

```dotenv
KNOCK_DOMAINS=example.com,example.net
KNOCK_DASHBOARD_DOMAIN=admin.example.org
KNOCK_DASHBOARD_PORT=8080
```

Both the UI and every API route, including health and rule schema, require this hostname on the dashboard port. Other hosts receive HTTP 421; HTTPS also requires matching TLS SNI. Forwarded-host headers do not override this check. Ports 80 and 443 handle public sites and payload requests. The dashboard hostname is not automatically added as a payload domain or zone. Using a separate registrable domain gives the dashboard a separate browser site from user-controlled payload content.

For a dashboard hostname under a payload apex delegated to Knock, such as `admin.example.com`, Knock obtains and renews its certificate using its in-memory DNS-01 solver. Certificate file settings may stay empty.

For a separate dashboard domain delegated to Knock, leave it out of `KNOCK_DOMAINS` and leave both certificate file settings empty. Knock serves authoritative DNS and obtains and renews a certificate for this dashboard domain without registering it as a payload apex. For example:

```dotenv
KNOCK_DOMAINS=example.com
KNOCK_DASHBOARD_DOMAIN=example.net
```

Delegate both `example.com` and `example.net` to the VPS, with nameserver glue as needed and public UDP/TCP port 53 reachable. The installer accepts these as the apex list and dashboard hostname respectively. The dashboard opens at `https://example.net:8080/`; only `example.com` is offered as a base domain for payload zones. Dashboard DNS serves A/AAAA, NS, SOA, `ns1.example.net` addresses, and `_acme-challenge.example.net` TXT records. Other subdomains return NXDOMAIN, and dashboard DNS queries do not enter payload interaction storage. A separate dashboard subdomain, such as `admin.example.org`, also works when that subdomain itself is delegated to Knock. If its parent zone stays with another provider without this delegation, use supplied certificates as described below.

For tenant isolation, prefer a separate registrable dashboard domain. Browser cookies do not isolate ports, and callback rules can serve user-controlled content. Knock reserves the configured dashboard hostname against zone creation, uses host-prefixed HTTPS session cookies, and renders captured payloads as escaped text. See [security and resource limits](SECURITY.md) for capacity limits and overload behavior.

For a dashboard hostname whose DNS remains with another provider, such as `admin.example.org`, create an A and/or AAAA record at that provider pointing to the VPS. Use DNS-only records when the provider's proxy cannot carry the dashboard port. Keep this domain out of `KNOCK_DOMAINS`. Knock cannot publish DNS-01 challenges at that external provider, so supply a certificate and matching unencrypted PEM private key. Payload domains still require delegation and `KNOCK_ACME_EMAIL` for their automatic certificates.

### Obtain and install an external certificate

On Debian/Ubuntu, one option is Certbot with a manual DNS challenge:

```sh
sudo apt-get update
sudo apt-get install -y certbot
sudo certbot certonly --manual --preferred-challenges dns \
  --cert-name knock-dashboard -d admin.example.org
```

Follow Certbot's prompt to publish the TXT value at `_acme-challenge.admin.example.org` using the external DNS provider. Wait for public DNS propagation before continuing. This works without moving the domain's nameservers to Knock. See the [official Certbot manual plugin instructions](https://eff-certbot.readthedocs.io/en/stable/using.html#manual).

From the Knock checkout, copy the full chain (leaf certificate first, then intermediates) and key into the ignored `certs/` directory:

```sh
sudo install -d -m 0700 certs/dashboard
sudo install -m 0600 /etc/letsencrypt/live/knock-dashboard/fullchain.pem certs/dashboard/fullchain.pem
sudo install -m 0600 /etc/letsencrypt/live/knock-dashboard/privkey.pem certs/dashboard/privkey.pem
```

For a first VPS install, provide these settings to the installer along with the required inputs, or enter the paths at its prompts:

```dotenv
KNOCK_DASHBOARD_DOMAIN=admin.example.org
KNOCK_DASHBOARD_CERT_FILE=certs/dashboard/fullchain.pem
KNOCK_DASHBOARD_KEY_FILE=certs/dashboard/privkey.pem
```

The installer records absolute certificate paths in `.env.vps` and grants the `knock` service account ownership of `certs/`. For an existing installation, edit `.env.vps` privately with `sudoedit .env.vps`, add these settings, and run the installer again. It preserves the database, existing configuration, and ACME state. Relative paths in `.env.vps` are resolved from the checkout by the service. For a manually run binary, use these paths from the checkout or provide absolute paths; its process must be able to read both files.

Both file settings are required together. Startup rejects unreadable files, mismatched keys, a certificate for another hostname, and expired or not-yet-valid certificates. Supplied dashboard certificates bypass dashboard ACME issuance and are loaded at startup.

For public Compose, use the container paths in `.env`:

```dotenv
KNOCK_DASHBOARD_DOMAIN=admin.example.org
KNOCK_DASHBOARD_CERT_FILE=/data/dashboard/fullchain.pem
KNOCK_DASHBOARD_KEY_FILE=/data/dashboard/privkey.pem
```

The Compose file mounts the checkout's `certs/dashboard/` at `/data/dashboard` read-only while preserving the existing ACME volume. Create the directory before starting Compose, including an empty directory when using automatic dashboard certificates. For supplied certificates, grant container UID/GID 10001 access:

```sh
sudo chown -R 10001:10001 certs/dashboard
sudo chmod 0700 certs/dashboard
sudo chmod 0600 certs/dashboard/fullchain.pem certs/dashboard/privkey.pem
```

### Renew supplied certificates

Knock does not renew supplied files. Certbot's manual mode requires repeating DNS validation unless you configure an authentication hook; a DNS provider plugin can automate issuance and renewal. See [Certbot renewal guidance](https://eff-certbot.readthedocs.io/en/stable/using.html#renewing-certificates). After renewing, replace both checkout files, restore service or container ownership and permissions, and restart Knock to load them.

For an existing VPS installation, repeat the copy commands above, then:

```sh
sudo chown -R knock:knock certs/dashboard
sudo chmod 0700 certs/dashboard
sudo systemctl restart knock.service
```

For Compose, restore UID/GID 10001 ownership and restart with `docker compose restart app`. Monitor certificate expiry and renew before it occurs. Keep private keys out of commits and logs.

## First use and checks

1. Visit the dashboard URL and sign in with the administrator account. Create a zone such as `probe.example.com` under a configured apex in **Domains & zones**.
2. Send a DNS query or HTTP request to the zone hostname. Open the zone's **Interactions** view to see the capture. Use **Rules** to match events or change callback responses, **Rule templates** to import shared rules, and **Users** to assign access.
3. Check `GET /api/health` on the **dashboard port**. A healthy database returns `{"status":"ok"}`. For public mode, also verify that the delegated DNS server is reachable from outside your VPS and that HTTPS opens without a certificate error.

Knock accepts and records SMTP traffic, including submitted AUTH credentials, but never forwards or relays mail. Treat the dashboard and database as sensitive because captured events can contain credentials and request bodies.

## Dependency updates

Go modules and npm packages are pinned by `go.mod`/`go.sum` and `ui/package-lock.json`. The installer uses `npm ci` when rebuilding the UI; pulling dependency updates and rerunning the installer applies them. By default, UI dependency updates take effect through updated shipped `ui/dist` assets; use `--build-ui` to rebuild them on the VPS. Weekly Dependabot updates cover Go, npm, and Docker build images. Expr uses its current `github.com/expr-lang/expr` module path. The local SMTP fork is based on the latest upstream release, v0.25.0; future upstream changes must be merged while preserving its OAST command capture and response behavior.
