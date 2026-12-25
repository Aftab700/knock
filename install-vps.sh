#!/usr/bin/env bash
# Install or update Knock directly on a Debian/Ubuntu VPS.
# Run as root from the source checkout that will host the installation.
# Set KNOCK_DOMAINS, KNOCK_PUBLIC_IP and/or KNOCK_PUBLIC_IPV6, KNOCK_ACME_EMAIL,
# KNOCK_ADMIN_USERNAME, and KNOCK_ADMIN_PASSWORD for unattended installation.
set -Eeuo pipefail
umask 077
export DEBIAN_FRONTEND=noninteractive LC_ALL=C

service_name=knock.service
unit_path=/etc/systemd/system/$service_name
scratch=
build_dir=
env_tmp=
source_dir=
mode=install
build_ui=0
non_interactive=0
config_options=0
admin_password_file=
password_option=

usage() {
  cat <<'EOF'
Usage: sudo ./install-vps.sh [OPTIONS] [SOURCE_DIRECTORY]

Actions (choose one; default: full install/update, rebuild, and restart):
  --rebuild-only          Build, test, and replace the binary without restarting
  --restart-only          Restart the installed service without building
  --rebuild-and-restart   Build, test, replace the binary, and restart
                         These actions require an existing installation and
                         skip host package, database, and firewall setup.
  --rebuild / --restart   Aliases for --rebuild-only / --restart-only

Build option:
  --build-ui             Rebuild the UI; install Node.js/npm only if needed
                         (also works with rebuild actions). By default, use
                         shipped ui/dist assets without Node.js/npm.

First-install configuration (flags override environment variables):
  --domains LIST                 Comma-separated registrable apex domains
  --public-ip ADDRESS            Public IPv4 address
  --public-ipv6 ADDRESS          Public IPv6 address
  --acme-email EMAIL             Let's Encrypt account email
  --admin-username USERNAME      Initial administrator username
  --admin-password PASSWORD      Initial administrator password
  --admin-password-file PATH     Read the password from a private file instead
  --dashboard-port PORT          Dashboard port (default 8080)
  --dashboard-domain HOSTNAME    Dashboard hostname (default first apex)
  --dashboard-cert-file PATH     Dashboard PEM full-chain file
  --dashboard-key-file PATH      Dashboard PEM private-key file
  --non-interactive              Never prompt; fail if required input is missing
  --source-dir PATH              Source checkout (also accepted positionally)
  -h, --help                     Show this help

Value options accept both --option VALUE and --option=VALUE.
Use --admin-password-file to keep the password out of command arguments and
shell history. Configuration flags are rejected when .env.vps already exists;
edit that file privately to change an existing installation's configuration.

Run from the checkout where Knock should be installed, or pass its path.
The checkout must remain at that path for the systemd service to run.
On first installation, set these variables or answer the prompts:
  KNOCK_DOMAINS          Comma-separated registrable apex domains
  KNOCK_PUBLIC_IP        Public IPv4 address of this VPS (optional with IPv6)
  KNOCK_PUBLIC_IPV6      Public IPv6 address of this VPS (optional with IPv4)
  KNOCK_ACME_EMAIL       Let's Encrypt account email
  KNOCK_ADMIN_USERNAME   Initial administrator username
  KNOCK_ADMIN_PASSWORD   Initial administrator password, 12-72 bytes; uppercase, lowercase, symbol

Optional: KNOCK_DASHBOARD_PORT (default 8080), KNOCK_DASHBOARD_DOMAIN
(default first apex), KNOCK_DASHBOARD_CERT_FILE and KNOCK_DASHBOARD_KEY_FILE
(PEM files, both required when dashboard DNS stays with another provider).
See INSTALL.md for external certificate issuance and renewal instructions.
Delegate each apex domain to this host before installing. The app must answer
public DNS-01 challenges before its HTTPS and SMTP listeners become ready.
For automatic dashboard TLS, also delegate the dashboard domain to this host;
it need not appear in KNOCK_DOMAINS and is not added as a payload domain.
The installer opens listener ports in active UFW or firewalld zones. Custom
nftables/iptables input policies must allow them before installation. Provider
and network firewalls must be configured outside this VPS.
Rerunning this script from the same checkout rebuilds and restarts the service
while preserving the database, .env.vps, and certificate storage there.
After downloading or pulling new code, rerun it from that source checkout (or
pass the checkout path). A successful build replaces the running app.
EOF
}

log() { printf '%s\n' "==> $*"; }
die() { printf 'Error: %s\n' "$*" >&2; exit 1; }
cleanup() {
  if [[ -n $env_tmp ]]; then rm -f -- "$env_tmp"; fi
  if [[ -n $build_dir ]]; then rm -rf -- "$build_dir"; fi
  if [[ -n $scratch ]]; then rm -rf -- "$scratch"; fi
}
trap cleanup EXIT

parse_args() {
  local option value name requested_mode
  while (( $# )); do
    case $1 in
      -h|--help) usage; exit 0;;
      --rebuild-only|--rebuild|--restart-only|--restart|--rebuild-and-restart)
        case $1 in
          --rebuild-only|--rebuild) requested_mode=rebuild;;
          --restart-only|--restart) requested_mode=restart;;
          --rebuild-and-restart) requested_mode=rebuild-restart;;
        esac
        [[ $mode == install || $mode == "$requested_mode" ]] || die 'Choose only one action switch.'
        mode=$requested_mode
        shift;;
      --non-interactive) non_interactive=1; shift;;
      --build-ui) build_ui=1; shift;;
      --source-dir|--source-dir=*|--domains|--domains=*|--public-ip|--public-ip=*|\
      --public-ipv6|--public-ipv6=*|--acme-email|--acme-email=*|\
      --admin-username|--admin-username=*|--admin-password|--admin-password=*|\
      --admin-password-file|--admin-password-file=*|--dashboard-port|--dashboard-port=*|\
      --dashboard-domain|--dashboard-domain=*|--dashboard-cert-file|--dashboard-cert-file=*|\
      --dashboard-key-file|--dashboard-key-file=*)
        option=${1%%=*}
        if [[ $1 == *=* ]]; then
          value=${1#*=}
          shift
        else
          (( $# >= 2 )) && [[ $2 != --* ]] || die "$option requires a value."
          value=$2
          shift 2
        fi
        [[ -n $value ]] || die "$option requires a non-empty value."
        case $option in
          --source-dir)
            [[ -z $source_dir ]] || die 'Specify the source directory only once.'
            source_dir=$value
            continue;;
          --domains) name=KNOCK_DOMAINS;;
          --public-ip) name=KNOCK_PUBLIC_IP;;
          --public-ipv6) name=KNOCK_PUBLIC_IPV6;;
          --acme-email) name=KNOCK_ACME_EMAIL;;
          --admin-username) name=KNOCK_ADMIN_USERNAME;;
          --admin-password|--admin-password-file)
            [[ -z $password_option || $password_option == "$option" ]] ||
              die 'Use either --admin-password or --admin-password-file.'
            password_option=$option
            if [[ $option == --admin-password-file ]]; then
              name=admin_password_file
            else
              name=KNOCK_ADMIN_PASSWORD
            fi;;
          --dashboard-port) name=KNOCK_DASHBOARD_PORT;;
          --dashboard-domain) name=KNOCK_DASHBOARD_DOMAIN;;
          --dashboard-cert-file) name=KNOCK_DASHBOARD_CERT_FILE;;
          --dashboard-key-file) name=KNOCK_DASHBOARD_KEY_FILE;;
        esac
        printf -v "$name" '%s' "$value"
        config_options=1;;
      --)
        shift
        if (( $# )); then
          [[ $# -eq 1 && -z $source_dir ]] || die 'Specify only one source directory.'
          source_dir=$1
        fi
        break;;
      -*) die "Unknown option: ${1%%=*}";;
      *)
        [[ -z $source_dir ]] || die 'Specify the source directory only once.'
        source_dir=$1
        shift;;
    esac
  done
}

parse_args "$@"
[[ $EUID -eq 0 ]] || die 'Run this script as root (sudo).'
[[ -f /etc/debian_version ]] || die 'This script requires a Debian-based OS.'
[[ -d /run/systemd/system ]] || die 'systemd must be PID 1 on this VPS.'
export -n KNOCK_ADMIN_PASSWORD DATABASE_URL

source_dir=${source_dir:-$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)}
[[ -f $source_dir/go.mod && -f $source_dir/ui/package-lock.json ]] ||
  die 'Source checkout is missing go.mod or ui/package-lock.json.'
app_dir=$(realpath -e -- "$source_dir") || die 'Could not resolve the source checkout path.'
[[ $app_dir != *$'\n'* && $app_dir != *$'\r'* ]] || die 'Checkout path cannot contain a newline.'
source_dir=$app_dir
if [[ $mode != restart && $build_ui == 0 ]]; then
  [[ -s $source_dir/ui/dist/index.html && -d $source_dir/ui/dist/assets ]] &&
    compgen -G "$source_dir/ui/dist/assets/*.js" >/dev/null ||
    die 'Built UI assets are missing from ui/dist; ship the complete built UI or rerun with --build-ui.'
fi
env_path=$app_dir/.env.vps
if [[ -e $env_path && $config_options == 1 ]]; then
  die 'Configuration flags apply only to the first install; edit .env.vps privately for an existing installation.'
fi
if [[ $mode != install ]]; then
  [[ -f $unit_path && -f $env_path && -x $app_dir/knock ]] ||
    die 'Action switches require an existing installation; run the full installer first.'
fi
# Match the path encoding used by older releases when recognizing their unit.
legacy_unit_path_value() {
  local value=$1
  value=${value//\\/\\\\}
  value=${value//\"/\\\"}
  value=${value//%/%%}
  printf '"%s"' "$value"
}

if [[ -e $unit_path ]]; then
  installed_dir=$(systemctl show -P WorkingDirectory "$service_name" 2>/dev/null || true)
  if [[ $installed_dir != "$app_dir" ]]; then
    # Older installer versions quoted path-valued directives, which systemd
    # treats as literal quote characters and rejects. Recognize that exact
    # legacy value so rerunning this installer can repair its own unit file.
    legacy_installed_dir=$(sed -n 's/^WorkingDirectory=//p' "$unit_path")
    legacy_expected_dir=$(legacy_unit_path_value "$app_dir")
    [[ $legacy_installed_dir != "$legacy_expected_dir" ]] || installed_dir=$app_dir
  fi
  [[ -n $installed_dir && $(realpath -m -- "$installed_dir") == "$app_dir" ]] ||
    die "$service_name already uses another directory ($installed_dir). Move its configuration and certificates deliberately before changing the service path."
fi

# Escape path-valued directives. ExecStart uses systemd's command-line syntax.
unit_path_value() {
  local value=$1
  value=${value//\\/\\\\}
  value=${value//%/%%}
  value=${value//\"/\\\"}
  value=${value// /\\x20}
  value=${value//$'\t'/\\x09}
  printf '%s' "$value"
}
unit_exec_path() {
  local value=$1
  value=${value//\$/\$\$}
  value=${value//\\/\\\\}
  value=${value//\"/\\\"}
  value=${value//%/%%}
  printf '"%s"' "$value"
}

prompt() {
  local name=$1 label=$2 secret=${3:-0} value
  [[ -n ${!name:-} ]] && return
  [[ $non_interactive == 0 ]] || die "$name is required in non-interactive mode."
  [[ -r /dev/tty ]] || die "$name is required when no terminal is attached."
  if [[ $secret == 1 ]]; then
    read -r -s -p "$label: " value </dev/tty || die "Could not read $name."
    printf '\n' >/dev/tty
  else
    read -r -p "$label: " value </dev/tty || die "Could not read $name."
  fi
  printf -v "$name" '%s' "$value"
}

validate_config() {
  local domain
  KNOCK_PUBLIC_IP=${KNOCK_PUBLIC_IP:-}
  KNOCK_PUBLIC_IPV6=${KNOCK_PUBLIC_IPV6:-}
  [[ ${KNOCK_DEV_HTTP_ONLY:-0} != 1 ]] || die 'KNOCK_DEV_HTTP_ONLY=1 is incompatible with public VPS installation.'
  [[ -n ${KNOCK_DOMAINS:-} ]] || die 'KNOCK_DOMAINS is empty.'
  [[ $KNOCK_DOMAINS != ,* && $KNOCK_DOMAINS != *, && $KNOCK_DOMAINS != *,,* ]] || die 'KNOCK_DOMAINS contains an empty entry.'
  IFS=, read -r -a domains <<< "$KNOCK_DOMAINS"
  for domain in "${domains[@]}"; do
    [[ $domain =~ ^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$ ]] ||
      die "Invalid apex domain: $domain"
    (( ${#domain} <= 253 )) || die "Apex domain is too long: $domain"
  done
  KNOCK_DASHBOARD_DOMAIN=${KNOCK_DASHBOARD_DOMAIN:-${domains[0]}}
  KNOCK_DASHBOARD_DOMAIN=${KNOCK_DASHBOARD_DOMAIN,,}
  KNOCK_DASHBOARD_DOMAIN=${KNOCK_DASHBOARD_DOMAIN%.}
  [[ $KNOCK_DASHBOARD_DOMAIN =~ ^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$ && ${#KNOCK_DASHBOARD_DOMAIN} -le 253 ]] ||
    die 'KNOCK_DASHBOARD_DOMAIN must be a hostname without a scheme, port, or path.'
  KNOCK_DASHBOARD_CERT_FILE=${KNOCK_DASHBOARD_CERT_FILE:-}
  KNOCK_DASHBOARD_KEY_FILE=${KNOCK_DASHBOARD_KEY_FILE:-}
  if [[ -n $KNOCK_DASHBOARD_CERT_FILE || -n $KNOCK_DASHBOARD_KEY_FILE ]]; then
    [[ -n $KNOCK_DASHBOARD_CERT_FILE && -n $KNOCK_DASHBOARD_KEY_FILE ]] ||
      die 'Set both KNOCK_DASHBOARD_CERT_FILE and KNOCK_DASHBOARD_KEY_FILE.'
    [[ $KNOCK_DASHBOARD_CERT_FILE == /* ]] || KNOCK_DASHBOARD_CERT_FILE=$app_dir/$KNOCK_DASHBOARD_CERT_FILE
    [[ $KNOCK_DASHBOARD_KEY_FILE == /* ]] || KNOCK_DASHBOARD_KEY_FILE=$app_dir/$KNOCK_DASHBOARD_KEY_FILE
    [[ -f $KNOCK_DASHBOARD_CERT_FILE && -f $KNOCK_DASHBOARD_KEY_FILE ]] ||
      die 'Dashboard certificate and key files must exist before installation; see INSTALL.md.'
  fi
  if [[ -n $KNOCK_PUBLIC_IP ]]; then
    [[ $KNOCK_PUBLIC_IP =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || die 'KNOCK_PUBLIC_IP must be an IPv4 address.'
    python3 -c 'import ipaddress,sys; ipaddress.IPv4Address(sys.argv[1])' "$KNOCK_PUBLIC_IP" 2>/dev/null ||
      die 'KNOCK_PUBLIC_IP must be a valid IPv4 address without leading zeros.'
  fi
  if [[ -n $KNOCK_PUBLIC_IPV6 ]]; then
    python3 -c 'import ipaddress,sys; ip=ipaddress.ip_address(sys.argv[1]); sys.exit(ip.version != 6 or ip.ipv4_mapped is not None or "%" in sys.argv[1])' "$KNOCK_PUBLIC_IPV6" 2>/dev/null ||
      die 'KNOCK_PUBLIC_IPV6 must be a valid IPv6 address.'
  fi
  [[ -n $KNOCK_PUBLIC_IP || -n $KNOCK_PUBLIC_IPV6 ]] ||
    die 'Set at least one of KNOCK_PUBLIC_IP or KNOCK_PUBLIC_IPV6.'
  [[ $KNOCK_ACME_EMAIL == *@* && $KNOCK_ACME_EMAIL != *[[:space:]]* ]] || die 'KNOCK_ACME_EMAIL is invalid.'
  if [[ ${mode:-install} == install ]]; then
    [[ $KNOCK_ADMIN_USERNAME =~ ^[a-z0-9.-]{1,64}$ ]] || die 'KNOCK_ADMIN_USERNAME must use 1-64 lowercase letters, digits, dots, or hyphens.'
    (( ${#KNOCK_ADMIN_PASSWORD} >= 12 && ${#KNOCK_ADMIN_PASSWORD} <= 72 )) || die 'KNOCK_ADMIN_PASSWORD must be 12-72 bytes.'
    [[ $KNOCK_ADMIN_PASSWORD != *$'\r'* && $KNOCK_ADMIN_PASSWORD != *$'\n'* ]] || die 'KNOCK_ADMIN_PASSWORD must be one line.'
    # Pass the secret to validation on stdin rather than in child process arguments.
    printf '%s' "$KNOCK_ADMIN_PASSWORD" | python3 -c '
import sys, unicodedata
password = sys.stdin.read()
categories = {unicodedata.category(c) for c in password}
sys.exit(not ("Lu" in categories and "Ll" in categories and
              any(category[0] in "PS" for category in categories)))
' || die 'KNOCK_ADMIN_PASSWORD must include an uppercase letter, a lowercase letter, and a punctuation or symbol character.'
  fi
  validate_dashboard_port
}

validate_dashboard_port() {
  local port
  KNOCK_DASHBOARD_PORT=${KNOCK_DASHBOARD_PORT:-8080}
  [[ $KNOCK_DASHBOARD_PORT =~ ^[0-9]{1,5}$ ]] || die 'KNOCK_DASHBOARD_PORT must be 1-65535.'
  port=$((10#$KNOCK_DASHBOARD_PORT))
  (( port >= 1 && port <= 65535 )) || die 'KNOCK_DASHBOARD_PORT must be 1-65535.'
  case $port in 25|53|80|443|465|587|2525) die 'Dashboard port conflicts with a protocol listener.';; esac
  KNOCK_DASHBOARD_PORT=$port
}

# EnvironmentFile supports shell-style double quotes, but does not expand $.
# Escape the characters special to both bash and systemd's parser.
env_line() {
  local name=$1 value=$2
  value=${value//\\/\\\\}
  value=${value//\"/\\\"}
  value=${value//\$/\\\$}
  value=${value//\`/\\\`}
  printf '%s="%s"\n' "$name" "$value"
}

listeners_ready() {
  local listening port
  listening=$(ss -H -lntu | awk '{ n=split($5, address, ":"); print $1 ":" address[n] }') || return 1
  [[ $'\n'"$listening"$'\n' == *$'\n'udp:53$'\n'* ]] || return 1
  for port in 25 53 80 443 465 587 2525 "$KNOCK_DASHBOARD_PORT"; do
    [[ $'\n'"$listening"$'\n' == *$'\n'"tcp:$port"$'\n'* ]] || return 1
  done
}

wait_ready() {
  local primary_domain attempt
  primary_domain=${KNOCK_DASHBOARD_DOMAIN:-${KNOCK_DOMAINS%%,*}}
  primary_domain=${primary_domain,,}
  primary_domain=${primary_domain%.}
  log 'Waiting for HTTPS health check; public DNS delegation is required for ACME'
  for (( attempt=0; attempt<180; attempt++ )); do
    if curl -fsSk --noproxy '*' --connect-timeout 2 --max-time 3 \
      --resolve "$primary_domain:$KNOCK_DASHBOARD_PORT:127.0.0.1" \
      "https://$primary_domain:$KNOCK_DASHBOARD_PORT/api/health" >/dev/null 2>&1 && listeners_ready; then
      log "Ready: https://$primary_domain:$KNOCK_DASHBOARD_PORT/"
      log "Manage the service with: systemctl status $service_name"
      return 0
    fi
    if ! systemctl is-active --quiet "$service_name"; then
      die "Service stopped. Inspect: journalctl -u $service_name -n 100 --no-pager"
    fi
    sleep 1
  done
  die "Service has not become ready. Verify DNS delegation and inspect: journalctl -u $service_name -n 100 --no-pager"
}

publish_binary() {
  # Rename a new inode over the binary so a running process keeps its old one.
  install -m 0755 "$release/knock" "$app_dir/.knock.new"
  mv -f "$app_dir/.knock.new" "$app_dir/knock"
}

prepare_dns_port() {
  local resolver_target dropin
  systemctl is-active --quiet systemd-resolved.service || return 0
  if ! ss -H -lntu | awk '$5 ~ /^127\.0\.0\.(53|54)(%[^:]*)?:53$/ { found=1 } END { exit !found }'; then
    return 0
  fi
  resolver_target=$(readlink -f /etc/resolv.conf) || die 'Could not inspect /etc/resolv.conf.'
  case $resolver_target in
    /run/systemd/resolve/stub-resolv.conf|/run/systemd/resolve/resolv.conf) ;;
    *) die 'systemd-resolved occupies port 53; configure its DNSStubListener=no and ensure /etc/resolv.conf uses upstream resolvers.';;
  esac
  [[ -f /run/systemd/resolve/resolv.conf ]] || die 'systemd-resolved has no upstream resolver file.'
  dropin=/etc/systemd/resolved.conf.d/knock.conf
  [[ ! -e $dropin ]] || die "$dropin already exists, but the DNS stub still occupies port 53."
  log 'Disabling the systemd-resolved loopback DNS stub to free port 53'
  install -d -m 0755 /etc/systemd/resolved.conf.d
  printf '[Resolve]\nDNSStubListener=no\n' > "$dropin"
  if [[ $resolver_target == /run/systemd/resolve/stub-resolv.conf ]]; then
    ln -sfn /run/systemd/resolve/resolv.conf /etc/resolv.conf
  fi
  systemctl restart systemd-resolved.service
  getent ahostsv4 go.dev >/dev/null || die 'DNS resolution failed after disabling the loopback stub.'
}

if [[ -e $env_path ]]; then
  [[ -f $env_path && ! -L $env_path ]] || die "$env_path must be a regular file."
  log 'Using existing configuration'
  # This file is owned by root and was written by this installer.
  set -a
  # shellcheck source=/dev/null
  . "$env_path"
  set +a
  export -n KNOCK_ADMIN_PASSWORD DATABASE_URL
  [[ -n ${DATABASE_URL:-} ]] || die "$env_path is missing DATABASE_URL."
  [[ ${KNOCK_CERT_STORAGE:-$app_dir/certs} == "$app_dir/certs" ]] ||
    die "$env_path must use $app_dir/certs for KNOCK_CERT_STORAGE."
else
  if [[ -n $admin_password_file ]]; then
    [[ -f $admin_password_file && -r $admin_password_file ]] || die 'Administrator password file must be a readable regular file.'
    KNOCK_ADMIN_PASSWORD=$(cat -- "$admin_password_file") || die 'Could not read administrator password file.'
  fi
  prompt KNOCK_DOMAINS 'Apex domains (comma-separated)'
  if [[ $non_interactive == 0 && -r /dev/tty && -z ${KNOCK_DASHBOARD_DOMAIN:-} ]]; then
    prompt KNOCK_DASHBOARD_DOMAIN 'Dashboard hostname (optional; defaults to first apex)'
  fi
  if [[ $non_interactive == 0 && -r /dev/tty && -n ${KNOCK_DASHBOARD_DOMAIN:-} && -z ${KNOCK_DASHBOARD_CERT_FILE:-} ]]; then
    prompt KNOCK_DASHBOARD_CERT_FILE 'Dashboard PEM full-chain path (optional for delegated domains)'
  fi
  if [[ -n ${KNOCK_DASHBOARD_CERT_FILE:-} ]]; then
    prompt KNOCK_DASHBOARD_KEY_FILE 'Dashboard PEM private-key path'
  fi
  if [[ -z ${KNOCK_PUBLIC_IP:-} && -z ${KNOCK_PUBLIC_IPV6:-} ]]; then
    prompt KNOCK_PUBLIC_IP 'Public IPv4 address (leave empty for IPv6-only)'
  fi
  if [[ $non_interactive == 0 && -r /dev/tty && -z ${KNOCK_PUBLIC_IPV6:-} ]]; then
    prompt KNOCK_PUBLIC_IPV6 'Public IPv6 address (optional)'
  fi
  prompt KNOCK_ACME_EMAIL 'ACME email'
  prompt KNOCK_ADMIN_USERNAME 'Admin username'
  prompt KNOCK_ADMIN_PASSWORD 'Admin password (12-72 bytes; uppercase, lowercase, punctuation or symbol)' 1
fi

if [[ $mode == restart ]]; then
  validate_dashboard_port
  log 'Restarting installed app service'
  systemctl restart "$service_name"
  wait_ready
  exit 0
fi

if [[ $mode == install ]]; then
  log 'Installing host packages'
  apt-get update
  apt-get install -y --no-install-recommends acl ca-certificates curl git iproute2 openssl passwd postgresql-common python3-minimal tar xz-utils
  prepare_dns_port
  [[ -f $source_dir/scripts/vps-firewall.sh ]] || die 'Source checkout is missing scripts/vps-firewall.sh.'
  # shellcheck source=scripts/vps-firewall.sh
  . "$source_dir/scripts/vps-firewall.sh"
fi
scratch=$(mktemp -d)
validate_config

case $(dpkg --print-architecture) in
  amd64) go_arch=amd64; node_arch=x64;;
  arm64) go_arch=arm64; node_arch=arm64;;
  *) die 'Only Debian amd64 and arm64 are supported.';;
esac

install -d -m 0755 "$app_dir/toolchains" "$app_dir/releases"
log 'Selecting the latest stable Go release'
curl -fL --retry 3 -o "$scratch/go-releases.json" 'https://go.dev/dl/?mode=json'
go_selection=$(python3 - "$scratch/go-releases.json" "$go_arch" <<'PYGO'
import json, re, sys
with open(sys.argv[1]) as manifest:
    releases = json.load(manifest)
for release in releases:
    version = release["version"]
    if not release.get("stable") or not re.fullmatch(r"go[0-9]+\.[0-9]+\.[0-9]+", version):
        continue
    if tuple(map(int, version[2:].split("."))) < (1, 27, 2):
        raise SystemExit("Go 1.27.2 or newer is required")
    for archive in release["files"]:
        if archive["os"] == "linux" and archive["arch"] == sys.argv[2] and archive["kind"] == "archive":
            print(version[2:], archive["sha256"])
            raise SystemExit(0)
raise SystemExit("No stable Go archive found")
PYGO
) || die 'Could not select the latest stable Go release.'
read -r go_version go_sha <<< "$go_selection"
[[ $go_version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ && $go_sha =~ ^[0-9a-f]{64}$ ]] || die 'Invalid Go release metadata.'
go_dir=$app_dir/toolchains/go$go_version
if [[ ! -x $go_dir/bin/go ]]; then
  log "Installing Go $go_version"
  go_archive=$scratch/go.tar.gz
  curl -fL --retry 3 -o "$go_archive" "https://go.dev/dl/go${go_version}.linux-${go_arch}.tar.gz"
  printf '%s  %s\n' "$go_sha" "$go_archive" | sha256sum -c - >/dev/null
  mkdir "$scratch/go-install"
  tar -xzf "$go_archive" -C "$scratch/go-install"
  mv "$scratch/go-install/go" "$go_dir"
fi
export PATH="$go_dir/bin:$PATH" GOTOOLCHAIN=local
[[ $(go env GOVERSION) == "go$go_version" ]] || die 'Cached Go toolchain does not match the selected release.'

# Only stable numeric releases satisfy the UI's minimum toolchain versions.
version_at_least() {
  local version=${1#v} minimum=$2 major minor patch min_major min_minor min_patch
  [[ $version =~ ^([0-9]+)\.([0-9]+)\.([0-9]+)$ ]] || return 1
  major=$((10#${BASH_REMATCH[1]}))
  minor=$((10#${BASH_REMATCH[2]}))
  patch=$((10#${BASH_REMATCH[3]}))
  IFS=. read -r min_major min_minor min_patch <<< "$minimum"
  (( major > min_major || (major == min_major &&
     (minor > min_minor || (minor == min_minor && patch >= min_patch))) ))
}

if [[ $build_ui == 1 ]]; then
  ui_minimums=$(python3 - "$source_dir/ui/package.json" <<'PYUI'
import json, re, sys
with open(sys.argv[1]) as package_file:
    engines = json.load(package_file)["engines"]
versions = []
for name in ("node", "npm"):
    match = re.fullmatch(r">=([0-9]+\.[0-9]+\.[0-9]+)", engines[name])
    if not match:
        raise SystemExit("Unsupported UI toolchain requirement: " + name)
    versions.append(match.group(1))
print(*versions)
PYUI
  ) || die 'Could not read UI toolchain requirements.'
  read -r node_minimum npm_minimum <<< "$ui_minimums"
  node_dir=
  node_installed=$(node --version 2>/dev/null || true)
  npm_installed=$(npm --version 2>/dev/null || true)
  if ! version_at_least "$node_installed" "$node_minimum" ||
     ! version_at_least "$npm_installed" "$npm_minimum"; then
    # Managed toolchains are not normally on PATH during a later invocation.
    for cached_node_dir in "$app_dir"/toolchains/node-v*-linux-"$node_arch"; do
      [[ -x $cached_node_dir/bin/node && -x $cached_node_dir/bin/npm ]] || continue
      node_installed=$("$cached_node_dir/bin/node" --version 2>/dev/null || true)
      npm_installed=$(PATH="$cached_node_dir/bin:$PATH" "$cached_node_dir/bin/npm" --version 2>/dev/null || true)
      if version_at_least "$node_installed" "$node_minimum" &&
         version_at_least "$npm_installed" "$npm_minimum"; then
        node_dir=$cached_node_dir
        export PATH="$node_dir/bin:$PATH"
        break
      fi
    done
  fi
  if version_at_least "$node_installed" "$node_minimum" &&
     version_at_least "$npm_installed" "$npm_minimum"; then
    log "Using installed Node.js $node_installed and npm $npm_installed"
  else
    log 'Selecting the latest stable Node.js release'
    node_manifest=$scratch/node-shasums.txt
    curl -fL --retry 3 -o "$node_manifest" https://nodejs.org/dist/latest/SHASUMS256.txt
    node_file=$(awk -v arch="$node_arch" '$2 ~ ("^node-v[0-9]+\\.[0-9]+\\.[0-9]+-linux-" arch "\\.tar\\.xz$") { print $2 }' "$node_manifest")
    [[ $node_file =~ ^node-v([0-9]+)\.([0-9]+)\.([0-9]+)-linux-(x64|arm64)\.tar\.xz$ ]] || die 'Could not find the stable Node.js archive.'
    node_version=${node_file%-linux-*}
    version_at_least "${node_version#node-}" "$node_minimum" || die "Node.js $node_minimum or newer is required."
    node_dir=$app_dir/toolchains/${node_file%.tar.xz}
    if [[ ! -x $node_dir/bin/node || ! -x $node_dir/bin/npm ]]; then
      log "Installing $node_version"
      node_archive=$scratch/$node_file
      node_sha=$(awk -v filename="$node_file" '$2 == filename { print $1 }' "$node_manifest")
      [[ $node_sha =~ ^[0-9a-f]{64}$ ]] || die 'Node.js checksum is missing or invalid.'
      curl -fL --retry 3 -o "$node_archive" "https://nodejs.org/dist/${node_version#node-}/$node_file"
      printf '%s  %s\n' "$node_sha" "$node_archive" | sha256sum -c - >/dev/null
      tar -xJf "$node_archive" -C "$app_dir/toolchains"
    fi
    export PATH="$node_dir/bin:$PATH"
    [[ $(node --version) == "${node_version#node-}" ]] || die 'Cached Node.js toolchain does not match the selected release.'
    npm_installed=$(npm --version 2>/dev/null || true)
    if ! version_at_least "$npm_installed" "$npm_minimum"; then
      export npm_config_cache=$app_dir/.cache/npm
      npm_version=$(npm view npm dist-tags.latest) || die 'Could not determine the latest npm release.'
      version_at_least "$npm_version" "$npm_minimum" || die 'Invalid or unsupported npm release metadata.'
      log "Installing npm $npm_version"
      npm install --global --prefix "$node_dir" "npm@$npm_version" --no-audit --no-fund
      version_at_least "$(npm --version)" "$npm_minimum" || die 'npm does not meet the UI requirements.'
    fi
  fi
  export npm_config_cache=$app_dir/.cache/npm
fi

# Go is now available: use the application's public-suffix rules before building
# or changing PostgreSQL, writing configuration, or replacing the running service.
log 'Checking apex and dashboard domains'
(cd "$source_dir" && KNOCK_DOMAINS="$KNOCK_DOMAINS" KNOCK_DASHBOARD_DOMAIN="$KNOCK_DASHBOARD_DOMAIN" \
  go run ./scripts/check-vps-domains.go) || die 'Domain validation failed; correct the configuration and rerun the installer.'

# PGDG supplies current stable PostgreSQL releases for Debian and Ubuntu.
# Keep existing cluster majors: a major upgrade requires a separate migration.
if [[ $mode == install ]]; then
  . /etc/os-release
  [[ ${ID:-} == debian || ${ID:-} == ubuntu ]] || die 'Only Debian and Ubuntu are supported.'
  [[ ${VERSION_CODENAME:-} =~ ^[a-z]+$ ]] || die 'Could not determine the OS codename.'
  log 'Configuring the official PostgreSQL package repository'
  pgdg_configured=0
  for apt_source in /etc/apt/sources.list /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources; do
    [[ -f $apt_source && $apt_source != /etc/apt/sources.list.d/knock-pgdg.sources ]] || continue
    if grep -Eq '^[[:space:]]*(deb[[:space:]]|URIs:).*https?://apt\.postgresql\.org/pub/repos/apt([[:space:]]|/?$)' "$apt_source"; then
      pgdg_configured=1
      break
    fi
  done
  if (( ! pgdg_configured )); then
    install -d -m 0755 /usr/share/postgresql-common/pgdg
    curl -fL --retry 3 -o "$scratch/pgdg.asc" https://www.postgresql.org/media/keys/ACCC4CF8.asc
    install -m 0644 "$scratch/pgdg.asc" /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc
    cat > /etc/apt/sources.list.d/knock-pgdg.sources <<EOF
Types: deb
URIs: https://apt.postgresql.org/pub/repos/apt
Suites: $VERSION_CODENAME-pgdg
Architectures: $go_arch
Components: main
Signed-By: /usr/share/postgresql-common/pgdg/apt.postgresql.org.asc
EOF
    chmod 0644 /etc/apt/sources.list.d/knock-pgdg.sources
  fi
  apt-get update
  cluster_versions=$(pg_lsclusters --no-header | awk '{ print $1 }' | sort -u)
  postgres_packages=()
  if [[ -n $cluster_versions ]]; then
    while IFS= read -r version; do
      [[ $version =~ ^[0-9]+$ ]] || die 'Invalid PostgreSQL cluster version.'
      postgres_packages+=("postgresql-$version" "postgresql-client-$version")
    done <<< "$cluster_versions"
    log 'Updating PostgreSQL within existing cluster majors; major migrations must be performed separately'
  else
    postgres_candidate=$(apt-cache policy postgresql | awk '$1 == "Candidate:" { print $2 }')
    [[ $postgres_candidate =~ ^([0-9]+)\+ ]] || die 'Could not determine the latest stable PostgreSQL major.'
    postgres_major=${BASH_REMATCH[1]}
    (( postgres_major >= 18 )) || die 'PostgreSQL 18 or newer is required for a fresh installation.'
    postgres_packages+=("postgresql-$postgres_major" "postgresql-client-$postgres_major")
    log "Installing PostgreSQL $postgres_major"
  fi
  apt-get install -y --no-install-recommends postgresql-common "${postgres_packages[@]}"
fi

log 'Building the Go binary'
build_dir=$(mktemp -d "$app_dir/releases/.build.XXXXXXXX")
tar -C "$source_dir" \
  --exclude='./.git' --exclude='./.agents' --exclude='./.codex' \
  --exclude='./.env*' --exclude='./ui/node_modules' \
  --exclude='./certs' --exclude='./sites' --exclude='./toolchains' --exclude='./releases' \
  --exclude='./source' --exclude='./.cache' --exclude='./knock' \
  --exclude='./knock.log' -cf - . | tar -C "$build_dir" -xf -
export GOMODCACHE=$app_dir/.cache/go-mod GOCACHE=$app_dir/.cache/go-build
export GOTOOLCHAIN=local CGO_ENABLED=0
unset KNOCK_TEST_DATABASE_URL
if [[ $build_ui == 1 ]]; then
  log 'Building the UI'
  npm --prefix "$build_dir/ui" ci --no-audit --no-fund
  npm --prefix "$build_dir/ui" run build
else
  log 'Using shipped ui/dist assets (default)'
fi
(cd "$build_dir" && go test -buildvcs=false ./... && go build -buildvcs=false -trimpath -ldflags='-s -w' -o knock .)
rm -rf -- "$build_dir/ui/node_modules"
release=$app_dir/releases/$(date -u +%Y%m%dT%H%M%SZ)-$$
mv "$build_dir" "$release"
build_dir=

if [[ $mode != install ]]; then
  publish_binary
  if [[ $mode == rebuild ]]; then
    log 'Binary rebuilt and installed; the running service will use it after its next restart.'
  else
    log 'Restarting updated app service'
    systemctl restart "$service_name"
    wait_ready
  fi
  exit 0
fi

log 'Setting up PostgreSQL and service account'
systemctl enable --now postgresql.service
runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -d postgres -Atqc 'SELECT 1' >/dev/null || die 'PostgreSQL is not ready.'
if [[ ! -e $env_path ]]; then
  role_exists=$(runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -d postgres -Atqc "SELECT 1 FROM pg_roles WHERE rolname='knock_vps'")
  db_exists=$(runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -d postgres -Atqc "SELECT 1 FROM pg_database WHERE datname='knock_vps'")
  [[ -z $role_exists && -z $db_exists ]] || die 'knock_vps PostgreSQL role/database already exists but .env.vps does not; refusing to overwrite credentials.'
  db_password=$(openssl rand -hex 32)
  printf "CREATE ROLE knock_vps LOGIN PASSWORD '%s';\n" "$db_password" |
    runuser -u postgres -- psql -X -v ON_ERROR_STOP=1 -d postgres >/dev/null
  runuser -u postgres -- createdb -O knock_vps knock_vps
  DATABASE_URL="postgres://knock_vps:$db_password@127.0.0.1:5432/knock_vps?sslmode=disable"
  env_tmp=$(mktemp "$app_dir/.env.vps.XXXXXXXX")
  {
    env_line DATABASE_URL "$DATABASE_URL"
    env_line KNOCK_DOMAINS "$KNOCK_DOMAINS"
    env_line KNOCK_PUBLIC_IP "$KNOCK_PUBLIC_IP"
    env_line KNOCK_PUBLIC_IPV6 "$KNOCK_PUBLIC_IPV6"
    env_line KNOCK_ACME_EMAIL "$KNOCK_ACME_EMAIL"
    env_line KNOCK_ADMIN_USERNAME "$KNOCK_ADMIN_USERNAME"
    env_line KNOCK_ADMIN_PASSWORD "$KNOCK_ADMIN_PASSWORD"
    env_line KNOCK_DASHBOARD_PORT "$KNOCK_DASHBOARD_PORT"
    env_line KNOCK_DASHBOARD_DOMAIN "$KNOCK_DASHBOARD_DOMAIN"
    env_line KNOCK_DASHBOARD_CERT_FILE "$KNOCK_DASHBOARD_CERT_FILE"
    env_line KNOCK_DASHBOARD_KEY_FILE "$KNOCK_DASHBOARD_KEY_FILE"
    env_line KNOCK_CERT_STORAGE "$app_dir/certs"
  } > "$env_tmp"
  chmod 0600 "$env_tmp"
  mv "$env_tmp" "$env_path"
  env_tmp=
fi

if ! id -u knock >/dev/null 2>&1; then
  useradd --system --user-group --home-dir "$app_dir" --shell /usr/sbin/nologin knock
fi
# A checkout under a private home directory still needs to be traversable by
# the service account. Grant only directory search permission on its parents.
parent=$app_dir
while [[ $parent != / ]]; do
  setfacl -m u:knock:--x -- "$parent"
  parent=$(dirname -- "$parent")
done
[[ ! -L $app_dir/certs ]] || die "$app_dir/certs must not be a symlink."
install -d -m 0750 -o knock -g knock "$app_dir/certs"
chown -R knock:knock "$app_dir/certs"

cat > "$unit_path" <<EOF
[Unit]
Description=Knock
Wants=network-online.target
After=network-online.target postgresql.service
Requires=postgresql.service

[Service]
Type=simple
User=knock
Group=knock
WorkingDirectory=$(unit_path_value "$app_dir")
EnvironmentFile=$(unit_path_value "$env_path")
ExecStart=$(unit_exec_path "$app_dir/knock")
Restart=on-failure
RestartSec=5s
UMask=0077
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=$(unit_path_value "$app_dir/certs")
ProtectHome=false
PrivateTmp=true

[Install]
WantedBy=multi-user.target
EOF
chmod 0644 "$unit_path"
# On the first install, ExecStart does not exist until the binary is placed.
if [[ -x $app_dir/knock ]]; then
  systemd-analyze verify "$unit_path"
fi
systemctl daemon-reload
systemctl enable "$service_name"
configure_host_firewall "$KNOCK_DASHBOARD_PORT"

# Keep the current app running until the replacement has built and passed tests.
log 'Stopping previous app service'
systemctl stop "$service_name"
occupied=$(ss -H -lntu | awk -v dashboard="$KNOCK_DASHBOARD_PORT" '
  { n=split($5, parts, ":"); port=parts[n];
    if (port == 25 || port == 53 || port == 80 || port == 443 ||
        port == 465 || port == 587 || port == 2525 || port == dashboard) print $5
  }' | sort -u)
[[ -z $occupied ]] || die "Required ports are already in use: $occupied. Resolve the conflict (often systemd-resolved on port 53) and rerun."

publish_binary
systemd-analyze verify "$unit_path"
log 'Starting updated app service'
systemctl start "$service_name"

wait_ready
log 'Host firewall checked for TCP 25, 53, 80, 443, 465, 587, 2525, the dashboard port, and UDP 53.'
