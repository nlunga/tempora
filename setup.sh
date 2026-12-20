#!/usr/bin/env bash
# Tempora setup: checks that this machine can run Tempora, installs what is
# missing, prepares the project and (once .env is configured) starts it.
#
# The default target is a production Linux server, following
# docs/DEPLOYMENT.md (Ubuntu 22.04/24.04 and Debian 11/12/13 are fully
# supported; Fedora, RHEL, Rocky and AlmaLinux on a best-effort basis).
#
#   sudo ./setup.sh               check, install, prepare, start when ready
#   sudo ./setup.sh --check       report only; change nothing
#   ./setup.sh --mode local       a development machine (any directory)
#   ./setup.sh --help             every option
#
# It is safe to run again: every step skips what is already done, and
# existing .env and secret files are never overwritten.
set -Eeuo pipefail

# ---- Requirements -----------------------------------------------------------------
readonly MIN_MEM_MB=900          # a "1 GB" VPS reports about 960 MB
readonly REC_MEM_MB=1800         # 2 GB recommended (docs/PERFORMANCE.md)
readonly MIN_DISK_GB=5           # images are built from source on the host
readonly REC_DISK_GB=10
readonly MIN_DOCKER_VERSION=24.0.0
readonly MIN_COMPOSE_VERSION=2.20.0
readonly EXPECTED_MODULE="github.com/nlunga/tempora"

# ---- Defaults (overridable by options) -------------------------------------------
MODE=server
INSTALL_DIR=/opt/tempora
APP_USER=tempora
PROFILE=""
CHECK_ONLY=0
ASSUME_YES=0
FIREWALL=0
START=1
RELOCATE=0

ORIG_ARGS=("$@")
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"

usage() {
  cat <<EOF
Usage: setup.sh [options]

Checks the system, installs missing software, prepares Tempora and starts it
once .env is configured. Defaults to a production Linux server.

Options:
  --mode server|local   server (default): production host, project must live
                        in --install-dir, creates the operator user.
                        local: a development machine, any directory.
  --check               Only report what is missing; change nothing.
  -y, --yes             Answer yes to every question (non-interactive).
  --install-dir DIR     Where the project must live in server mode
                        (default: $INSTALL_DIR).
  --relocate            Copy the project into --install-dir if it is
                        elsewhere, then continue from there.
  --user NAME           Unprivileged operator account (default: $APP_USER).
  --profile 1gb|2gb|4gb Deployment profile (default: chosen from RAM).
  --firewall            Configure ufw: allow SSH, 25, 80, 443; deny the rest.
  --no-start            Prepare everything but do not start the stack.
  -h, --help            Show this help.
EOF
}

# ---- Output -------------------------------------------------------------------------
if [ -t 1 ]; then
  C_RED=$'\033[31m' C_GRN=$'\033[32m' C_YLW=$'\033[33m' C_BLU=$'\033[34m' C_BLD=$'\033[1m' C_RST=$'\033[0m'
else
  C_RED="" C_GRN="" C_YLW="" C_BLU="" C_BLD="" C_RST=""
fi
FAILURES=0
WARNINGS=0
MISSING_PKGS=()
NEED_DOCKER=0
CONFIG_READY=1

section() { printf '\n%s== %s ==%s\n' "$C_BLD" "$*" "$C_RST"; }
ok()      { printf '  %sok%s     %s\n' "$C_GRN" "$C_RST" "$*"; }
info()    { printf '  %s..%s     %s\n' "$C_BLU" "$C_RST" "$*"; }
warn()    { printf '  %swarn%s   %s\n' "$C_YLW" "$C_RST" "$*"; WARNINGS=$((WARNINGS + 1)); }
fail()    { printf '  %sFAIL%s   %s\n' "$C_RED" "$C_RST" "$*"; FAILURES=$((FAILURES + 1)); }
die()     { printf '\n%sError:%s %s\n' "$C_RED" "$C_RST" "$*" >&2; exit 1; }

trap 'die "line $LINENO: \"$BASH_COMMAND\" failed (exit $?)"' ERR

# confirm "question" [default y|n] -> 0 for yes
confirm() {
  local q="$1" def="${2:-y}" ans hint="[Y/n]"
  [ "$def" = n ] && hint="[y/N]"
  if [ "$ASSUME_YES" = 1 ]; then return 0; fi
  if [ ! -t 0 ]; then [ "$def" = y ]; return; fi
  read -r -p "  ?      $q $hint " ans || true
  ans="${ans:-$def}"
  [[ "$ans" =~ ^[Yy] ]]
}

have() { command -v "$1" >/dev/null 2>&1; }

# version_ge A B -> true when A >= B (dotted numeric versions)
version_ge() {
  [ "$(printf '%s\n%s\n' "$2" "$1" | sort -t. -k1,1n -k2,2n -k3,3n | head -n1)" = "$2" ]
}

# ---- Options ----------------------------------------------------------------------
while [ $# -gt 0 ]; do
  case "$1" in
    --mode)        MODE="${2:-}"; shift ;;
    --mode=*)      MODE="${1#*=}" ;;
    --check)       CHECK_ONLY=1 ;;
    -y|--yes)      ASSUME_YES=1 ;;
    --install-dir) INSTALL_DIR="${2:-}"; shift ;;
    --install-dir=*) INSTALL_DIR="${1#*=}" ;;
    --relocate)    RELOCATE=1 ;;
    --user)        APP_USER="${2:-}"; shift ;;
    --user=*)      APP_USER="${1#*=}" ;;
    --profile)     PROFILE="${2:-}"; shift ;;
    --profile=*)   PROFILE="${1#*=}" ;;
    --firewall)    FIREWALL=1 ;;
    --no-start)    START=0 ;;
    -h|--help)     usage; exit 0 ;;
    *)             usage >&2; die "unknown option: $1" ;;
  esac
  shift
done

case "$MODE" in server|local) ;; *) die "--mode must be server or local" ;; esac
case "$PROFILE" in ""|1gb|2gb|4gb) ;; *) die "--profile must be 1gb, 2gb or 4gb" ;; esac
[ -n "$INSTALL_DIR" ] || die "--install-dir needs a value"
[[ "$APP_USER" =~ ^[a-z_][a-z0-9_-]*$ ]] || die "invalid --user name: $APP_USER"

printf '%sTempora setup%s (mode: %s%s)\n' "$C_BLD" "$C_RST" "$MODE" \
  "$([ "$CHECK_ONLY" = 1 ] && echo ', check only')"

# ---- 1. Project directory -----------------------------------------------------------
section "Project"

[ -f "$SCRIPT_DIR/go.mod" ] && [ -f "$SCRIPT_DIR/docker-compose.yml" ] && [ -f "$SCRIPT_DIR/.env.example" ] \
  || die "$SCRIPT_DIR is not a Tempora checkout (go.mod, docker-compose.yml or .env.example missing)"
module="$(awk '/^module /{print $2; exit}' "$SCRIPT_DIR/go.mod")"
[ "$module" = "$EXPECTED_MODULE" ] || die "$SCRIPT_DIR/go.mod declares $module, expected $EXPECTED_MODULE"
ok "Tempora checkout at $SCRIPT_DIR"

if [ -d "$SCRIPT_DIR/.git" ] && have git; then
  branch="$(git -C "$SCRIPT_DIR" rev-parse --abbrev-ref HEAD 2>/dev/null || echo '?')"
  commit="$(git -C "$SCRIPT_DIR" rev-parse --short HEAD 2>/dev/null || echo '?')"
  ok "git $branch @ $commit"
elif [ ! -d "$SCRIPT_DIR/.git" ]; then
  warn "not a git clone: updates with 'git pull' (docs/MAINTENANCE.md) will not work"
fi

# Work from the project root whatever directory the script was called from.
cd "$SCRIPT_DIR"

# ---- 2. Platform --------------------------------------------------------------------
section "Platform"

OS="$(uname -s)"
ARCH="$(uname -m)"
DISTRO_ID="" DISTRO_LIKE="" DISTRO_VERSION="" DISTRO_NAME="" PKG=""

if [ "$OS" != Linux ]; then
  if [ "$MODE" = server ]; then
    die "server mode needs Linux; this is $OS. Use --mode local on a development machine."
  fi
  warn "$OS: requirements are checked, but nothing is installed automatically"
else
  if [ -r /etc/os-release ]; then
    # shellcheck disable=SC1091
    . /etc/os-release
    DISTRO_ID="${ID:-}" DISTRO_LIKE="${ID_LIKE:-}" DISTRO_VERSION="${VERSION_ID:-}" DISTRO_NAME="${PRETTY_NAME:-$ID}"
  fi
  case "$DISTRO_ID" in
    ubuntu)
      PKG=apt
      case "$DISTRO_VERSION" in 22.04|24.04|26.04) ok "$DISTRO_NAME" ;;
        *) warn "$DISTRO_NAME: tested releases are Ubuntu 22.04 and 24.04 LTS" ;; esac ;;
    debian)
      PKG=apt
      case "$DISTRO_VERSION" in 11|12|13) ok "$DISTRO_NAME" ;;
        *) warn "$DISTRO_NAME: tested releases are Debian 11, 12 and 13" ;; esac ;;
    fedora|rhel|rocky|almalinux|centos)
      PKG=dnf; warn "$DISTRO_NAME: supported on a best-effort basis (docs assume Ubuntu/Debian)" ;;
    *)
      if [[ " $DISTRO_LIKE " == *" debian "* || " $DISTRO_LIKE " == *" ubuntu "* ]]; then
        PKG=apt; warn "$DISTRO_NAME: Debian derivative, best effort"
      elif [[ " $DISTRO_LIKE " == *" rhel "* || " $DISTRO_LIKE " == *" fedora "* ]]; then
        PKG=dnf; warn "$DISTRO_NAME: RHEL derivative, best effort"
      else
        fail "${DISTRO_NAME:-unknown distribution}: unsupported, install Docker, git, make and curl yourself"
      fi ;;
  esac
fi

case "$ARCH" in
  x86_64|amd64|aarch64|arm64) ok "architecture $ARCH" ;;
  *) fail "architecture $ARCH: images are built for amd64 and arm64 only" ;;
esac

# ---- Privileges ---------------------------------------------------------------
SUDO=""
if [ "$OS" = Linux ] && [ "$(id -u)" -ne 0 ]; then
  if [ "$MODE" = server ] && [ "$CHECK_ONLY" = 0 ]; then
    have sudo || die "run as root: server setup installs packages and creates a user"
    info "re-running with sudo"
    exec sudo -- bash "$SCRIPT_DIR/setup.sh" "${ORIG_ARGS[@]}"
  fi
  # Never prompt during checks: probes fall back to sudo only with cached credentials.
  have sudo && SUDO="sudo -n"
fi

# The account that owns and runs the project. Root never runs the stack.
if [ "$MODE" = server ]; then
  OWNER="$APP_USER"
else
  OWNER="${SUDO_USER:-$(id -un)}"
fi

# Run a command as the project owner (keeps secrets readable by them).
as_owner() {
  if [ "$(id -un)" = "$OWNER" ]; then
    "$@"
  elif [ "$(id -u)" -eq 0 ]; then
    if have runuser; then runuser -u "$OWNER" -- "$@"; else sudo -u "$OWNER" -H -- "$@"; fi
  else
    sudo -u "$OWNER" -H -- "$@"
  fi
}

# ---- 3. Install location ---------------------------------------------------------
section "Install location"

if [ "$MODE" = local ]; then
  ok "local mode: $SCRIPT_DIR"
else
  target="$INSTALL_DIR"
  [ -d "$target" ] && target="$(cd "$target" && pwd -P)"
  if [ "$SCRIPT_DIR" = "$target" ]; then
    ok "project is in $INSTALL_DIR"
  else
    fail "project is in $SCRIPT_DIR, but a server install must live in $INSTALL_DIR"
    if [ "$CHECK_ONLY" = 1 ]; then
      info "rerun with --relocate to copy it there, or --install-dir $SCRIPT_DIR to accept this path"
    elif [ "$RELOCATE" = 1 ] || confirm "Copy the project to $INSTALL_DIR and continue from there?" y; then
      if [ -e "$INSTALL_DIR" ] && [ -n "$(ls -A "$INSTALL_DIR" 2>/dev/null)" ]; then
        die "$INSTALL_DIR exists and is not empty; move it aside or choose --install-dir"
      fi
      mkdir -p "$INSTALL_DIR"
      # -a keeps permissions, so ./secrets stays 0700 and .env stays private.
      cp -a "$SCRIPT_DIR/." "$INSTALL_DIR/"
      ok "copied to $INSTALL_DIR"
      info "continuing from $INSTALL_DIR/setup.sh (the copy in $SCRIPT_DIR can be removed)"
      args=()
      for a in "${ORIG_ARGS[@]}"; do [ "$a" = --relocate ] || args+=("$a"); done
      exec bash "$INSTALL_DIR/setup.sh" "${args[@]}"
    else
      die "move the project to $INSTALL_DIR (git clone https://github.com/nlunga/tempora.git $INSTALL_DIR), or pass --install-dir $SCRIPT_DIR"
    fi
  fi
fi

# ---- 4. Hardware -------------------------------------------------------------------
section "Hardware"

MEM_MB=0
if [ -r /proc/meminfo ]; then
  MEM_MB=$(( $(awk '/^MemTotal:/{print $2}' /proc/meminfo) / 1024 ))
  SWAP_MB=$(( $(awk '/^SwapTotal:/{print $2}' /proc/meminfo) / 1024 ))
elif have sysctl; then
  MEM_MB=$(( $(sysctl -n hw.memsize 2>/dev/null || echo 0) / 1024 / 1024 ))
  SWAP_MB=0
fi

if [ "$MEM_MB" -ge "$REC_MEM_MB" ]; then
  ok "memory ${MEM_MB} MB"
elif [ "$MEM_MB" -ge "$MIN_MEM_MB" ]; then
  warn "memory ${MEM_MB} MB: works with the constrained 1gb profile; 2 GB is recommended"
else
  fail "memory ${MEM_MB} MB: at least 1 GB is required"
fi

NEED_SWAP=0
if [ "$OS" = Linux ] && [ "$MEM_MB" -lt 2000 ]; then
  if [ "$SWAP_MB" -ge 1000 ]; then
    ok "swap ${SWAP_MB} MB"
  else
    warn "under 2 GB RAM and no swap: image builds may run out of memory"
    NEED_SWAP=1
  fi
fi

CPUS="$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 1)"
ok "$CPUS CPU core(s)"

# Free space where the project and Docker's images live.
disk_free_gb() { df -Pk "$1" 2>/dev/null | awk 'NR==2 {printf "%d", $4/1024/1024}'; }
docker_root=/var/lib/docker
[ -d "$docker_root" ] || docker_root=/var/lib
[ "$OS" = Linux ] || docker_root="$SCRIPT_DIR"
disk_paths=("$SCRIPT_DIR")
# Check Docker's storage too when it is on a different filesystem.
[ "$(df -P "$SCRIPT_DIR" | awk 'NR==2{print $1}')" = "$(df -P "$docker_root" | awk 'NR==2{print $1}')" ] \
  || disk_paths+=("$docker_root")
for path in "${disk_paths[@]}"; do
  free="$(disk_free_gb "$path")"
  [ -n "$free" ] || continue
  if [ "$free" -ge "$REC_DISK_GB" ]; then
    ok "disk ${free} GB free at $path"
  elif [ "$free" -ge "$MIN_DISK_GB" ]; then
    warn "disk ${free} GB free at $path: ${REC_DISK_GB} GB recommended"
  else
    fail "disk ${free} GB free at $path: at least ${MIN_DISK_GB} GB needed to build the images"
  fi
done

if [ -z "$PROFILE" ]; then
  if   [ "$MEM_MB" -ge 3600 ]; then PROFILE=4gb
  elif [ "$MEM_MB" -ge "$REC_MEM_MB" ]; then PROFILE=2gb
  else PROFILE=1gb; fi
  ok "deployment profile $PROFILE (chosen from RAM; override with --profile)"
else
  ok "deployment profile $PROFILE"
fi

# ---- 5. Software -------------------------------------------------------------------
section "Software"

# command:apt-package:dnf-package
TOOLS=(
  "git:git:git"
  "make:make:make"
  "curl:curl:curl"
  "nc:netcat-openbsd:nmap-ncat"
  "dig:dnsutils:bind-utils"
)
[ "$OS" = Linux ] && TOOLS+=("ss:iproute2:iproute")
[ "$MODE" = server ] && [ "$PKG" = apt ] && TOOLS+=("unattended-upgrade:unattended-upgrades:")
[ "$FIREWALL" = 1 ] && TOOLS+=("ufw:ufw:ufw")

check_tools() {
  MISSING_PKGS=()
  local entry cmd apt dnf pkg
  for entry in "${TOOLS[@]}"; do
    IFS=: read -r cmd apt dnf <<<"$entry"
    if have "$cmd"; then
      ok "$cmd"
    else
      pkg="$apt"; [ "$PKG" = dnf ] && pkg="$dnf"
      if [ "$cmd" = dig ] || [ "$cmd" = unattended-upgrade ]; then
        warn "$cmd not installed (${pkg:-optional})"
      else
        fail "$cmd not installed${pkg:+ (package $pkg)}"
      fi
      [ -n "$pkg" ] && MISSING_PKGS+=("$pkg")
    fi
  done
  # ca-certificates is needed for every HTTPS download.
  if [ "$OS" = Linux ] && [ ! -s /etc/ssl/certs/ca-certificates.crt ] && [ ! -s /etc/pki/tls/certs/ca-bundle.crt ]; then
    fail "CA certificates missing"; MISSING_PKGS+=(ca-certificates)
  fi
}

check_docker() {
  NEED_DOCKER=0
  if ! have docker; then
    fail "docker not installed"; NEED_DOCKER=1; return
  fi
  local v cv
  # From the client alone: works even while the daemon is down.
  v="$(docker --version | sed -E 's/[^0-9]*([0-9]+\.[0-9]+(\.[0-9]+)?).*/\1/')"
  v="${v%%[-+]*}"
  if version_ge "$v" "$MIN_DOCKER_VERSION"; then ok "docker $v"
  else fail "docker $v: $MIN_DOCKER_VERSION or newer needed (distribution packages are often too old)"; NEED_DOCKER=1; fi

  if cv="$(docker compose version --short 2>/dev/null)"; then
    cv="${cv#v}"; cv="${cv%%[-+]*}"
    if version_ge "$cv" "$MIN_COMPOSE_VERSION"; then ok "docker compose $cv"
    else fail "docker compose $cv: $MIN_COMPOSE_VERSION or newer needed"; NEED_DOCKER=1; fi
  else
    fail "docker compose v2 plugin missing ('docker-compose' v1 is not supported)"; NEED_DOCKER=1
  fi

  if docker buildx version >/dev/null 2>&1; then ok "docker buildx"
  else fail "docker buildx plugin missing (the Dockerfile needs BuildKit)"; NEED_DOCKER=1; fi

  if docker info >/dev/null 2>&1 || { [ -n "$SUDO" ] && $SUDO docker info >/dev/null 2>&1; }; then
    ok "docker daemon running"
  else
    fail "docker daemon not running or not reachable"
    [ "$NEED_DOCKER" = 1 ] || NEED_DOCKER=2   # installed, only needs starting
  fi
}

SW_F0=$FAILURES SW_W0=$WARNINGS
check_tools
check_docker
SW_FAILS=$((FAILURES - SW_F0)) SW_WARNS=$((WARNINGS - SW_W0))

if [ "$MODE" = local ]; then
  # Only needed for development without Docker (make dev-*); never installed.
  if have go; then ok "go $(go env GOVERSION 2>/dev/null) (toolchain from go.mod is fetched automatically)"
  else info "go not installed: only needed for 'make dev-api' / 'make dev-mailer'"; fi
  if have node; then
    nv="$(node --version | tr -d v)"
    if version_ge "$nv" 22.0.0; then ok "node $nv"; else warn "node $nv: 22 or newer needed for 'make dev-web'"; fi
  else info "node not installed: only needed for 'make dev-web'"; fi
fi

# ---- 6. Network ---------------------------------------------------------------------
section "Network"

for url in https://download.docker.com https://registry-1.docker.io/v2/ https://gcr.io https://proxy.golang.org https://registry.npmjs.org; do
  if have curl; then
    if curl -sS -o /dev/null --max-time 10 "$url" 2>/dev/null; then ok "reach ${url#https://}"
    else fail "cannot reach $url (needed to install Docker and build the images)"; fi
  fi
done

env_get() {  # env_get NAME [default] -> value from .env, else .env.example, else default
  local f v
  for f in .env .env.example; do
    [ -f "$f" ] || continue
    v="$(sed -n -E "s/^$1=(.*)$/\1/p" "$f" | tail -n1)"
    v="${v%\"}"; v="${v#\"}"; v="${v%\'}"; v="${v#\'}"
    if grep -q -E "^$1=" "$f"; then printf '%s' "${v:-${2:-}}"; return; fi
  done
  printf '%s' "${2:-}"
}

HTTP_PORT="$(env_get TEMPORA_HTTP_PORT 80)"
HTTPS_PORT="$(env_get TEMPORA_HTTPS_PORT 443)"
SMTP_PORT="$(env_get TEMPORA_SMTP_PORT 25)"
PREVIEW_PORT="$(env_get TEMPORA_PREVIEW_PORT 8090)"

stack_running() { [ -n "$(docker compose -p tempora ps -q 2>/dev/null)" ]; }

if have ss; then
  for port in "$SMTP_PORT" "$HTTP_PORT" "$HTTPS_PORT" "$PREVIEW_PORT"; do
    line="$(ss -Hltnp "sport = :$port" 2>/dev/null | head -n1 || true)"
    if [ -z "$line" ]; then
      ok "port $port free"
    elif stack_running && { [[ "$line" == *docker-proxy* ]] || [[ "$line" != *users:* ]]; }; then
      ok "port $port used by the running Tempora stack"
    else
      proc="$(sed -nE 's/.*users:\(\("([^"]+)".*/\1/p' <<<"$line")"
      fail "port $port already in use${proc:+ by $proc}: stop it, or change the port in .env"
    fi
  done
elif [ "$OS" = Linux ]; then
  info "ss missing: port checks run after it is installed (rerun the script)"
fi

if [ "$MODE" = server ]; then
  info "inbound TCP 25 cannot be tested from here: some providers block it, see docs/DEPLOYMENT.md §1"
fi

# ---- 7. Install what is missing ---------------------------------------------------
pkg_install() {
  case "$PKG" in
    apt) DEBIAN_FRONTEND=noninteractive apt-get -y -q install "$@" ;;
    dnf) dnf -y -q install "$@" ;;
  esac
}

install_docker() {
  info "installing Docker Engine and the Compose plugin from Docker's repository"
  if [ "$PKG" = apt ]; then
    # Remove distribution packages that conflict with docker-ce.
    for p in docker.io docker-compose docker-compose-v2 docker-doc podman-docker containerd runc; do
      dpkg -s "$p" >/dev/null 2>&1 && apt-get -y -q remove "$p"
    done
    # Ubuntu and its derivatives use Ubuntu's repository and codename; Debian
    # and its derivatives use Debian's (/etc/os-release was sourced above).
    local repo_os=debian codename="${VERSION_CODENAME:-}"
    if [ "$DISTRO_ID" = ubuntu ] || [ -n "${UBUNTU_CODENAME:-}" ]; then
      repo_os=ubuntu codename="${UBUNTU_CODENAME:-$codename}"
    fi
    [ -n "$codename" ] || die "cannot determine the release codename for Docker's repository"
    install -m 0755 -d /etc/apt/keyrings
    curl -fsSL "https://download.docker.com/linux/$repo_os/gpg" -o /etc/apt/keyrings/docker.asc
    chmod a+r /etc/apt/keyrings/docker.asc
    echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/$repo_os $codename stable" \
      > /etc/apt/sources.list.d/docker.list
    apt-get -q update
  else
    local repo_os=rhel
    case "$DISTRO_ID" in fedora) repo_os=fedora ;; centos) repo_os=centos ;; esac
    dnf -y -q remove docker docker-client docker-client-latest docker-common docker-latest \
      docker-latest-logrotate docker-logrotate docker-engine podman-docker >/dev/null 2>&1 || true
    curl -fsSL "https://download.docker.com/linux/$repo_os/docker-ce.repo" -o /etc/yum.repos.d/docker-ce.repo
  fi
  pkg_install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
}

if [ "$CHECK_ONLY" = 0 ] && [ "$OS" = Linux ]; then
  section "Install"
  if [ -z "$PKG" ]; then
    warn "no supported package manager: install the missing software yourself"
  else
    if [ "${#MISSING_PKGS[@]}" -gt 0 ] || [ "$NEED_DOCKER" = 1 ]; then
      if [ "$(id -u)" -ne 0 ]; then
        info "missing software needs root: rerun with sudo"
      elif confirm "Install missing software: ${MISSING_PKGS[*]:-}$([ "$NEED_DOCKER" = 1 ] && echo ' docker')?" y; then
        if [ "$PKG" = apt ]; then apt-get -q update; fi
        if [ "$PKG" = apt ]; then pkg_install ca-certificates curl gnupg "${MISSING_PKGS[@]}"
        else pkg_install ca-certificates curl "${MISSING_PKGS[@]}"; fi
        [ "$NEED_DOCKER" = 1 ] && install_docker
        ok "packages installed"
      fi
    else
      ok "nothing to install"
    fi

    if have docker && have systemctl && [ "$(id -u)" -eq 0 ]; then
      systemctl enable --now docker >/dev/null 2>&1 && ok "docker service enabled and running"
    fi

    if [ "$MODE" = server ] && [ "$(id -u)" -eq 0 ]; then
      # Operator account (docs/DEPLOYMENT.md §1).
      if id "$APP_USER" >/dev/null 2>&1; then
        ok "user $APP_USER exists"
      else
        useradd --create-home --shell /bin/bash "$APP_USER"
        ok "created user $APP_USER (no password; log in with an SSH key)"
        if [ -n "${SUDO_USER:-}" ] && [ -s "/home/$SUDO_USER/.ssh/authorized_keys" ]; then src="/home/$SUDO_USER/.ssh/authorized_keys"
        elif [ -s /root/.ssh/authorized_keys ]; then src=/root/.ssh/authorized_keys
        else src=""; fi
        if [ -n "$src" ]; then
          install -d -m 700 -o "$APP_USER" -g "$APP_USER" "/home/$APP_USER/.ssh"
          install -m 600 -o "$APP_USER" -g "$APP_USER" "$src" "/home/$APP_USER/.ssh/authorized_keys"
          ok "copied SSH keys from $src"
        fi
      fi
      if getent group docker >/dev/null && [[ " $(id -nG "$APP_USER") " != *" docker "* ]]; then
        usermod -aG docker "$APP_USER"
        ok "added $APP_USER to the docker group (equivalent to root: keep it to administrators)"
      fi

      if [ "$NEED_SWAP" = 1 ] && [ ! -e /swapfile ] && confirm "Create a 2 GB swap file at /swapfile?" y; then
        fallocate -l 2G /swapfile 2>/dev/null || dd if=/dev/zero of=/swapfile bs=1M count=2048 status=none
        chmod 600 /swapfile && mkswap /swapfile >/dev/null && swapon /swapfile
        grep -q '^/swapfile ' /etc/fstab || echo '/swapfile none swap sw 0 0' >> /etc/fstab
        ok "2 GB swap enabled"
      fi

      if [ "$FIREWALL" = 1 ] && have ufw; then
        ssh_port="$(sshd -T 2>/dev/null | awk '/^port /{print $2; exit}')"
        ssh_port="${ssh_port:-22}"
        ufw default deny incoming >/dev/null
        ufw default allow outgoing >/dev/null
        for p in "$ssh_port" 25 80 443; do ufw allow "$p/tcp" >/dev/null; done
        ufw --force enable >/dev/null
        ok "ufw enabled: $ssh_port (ssh), 25, 80, 443 open"
        info "also open these in your provider's cloud firewall, if it has one"
      fi
    fi
  fi

  # Replace the first software results with the post-install ones.
  section "Re-check"
  FAILURES=$((FAILURES - SW_FAILS)) WARNINGS=$((WARNINGS - SW_WARNS))
  check_tools
  check_docker
fi

# ---- 8. Project files --------------------------------------------------------------
section "Configuration"

if [ "$CHECK_ONLY" = 0 ] && id "$OWNER" >/dev/null 2>&1; then
  if [ "$MODE" = server ] && [ "$(id -u)" -eq 0 ]; then
    chown -R "$OWNER:$OWNER" "$SCRIPT_DIR"
    ok "$SCRIPT_DIR owned by $OWNER"
  fi
  if [ ! -f .env ]; then
    as_owner cp .env.example .env
    ok "created .env from .env.example"
  else
    ok ".env exists (kept)"
  fi
  chmod 600 .env
  as_owner sh deploy/scripts/generate-secrets.sh secrets | sed 's/^/         /'
  ok "secrets ready in ./secrets"
elif [ ! -f .env ]; then
  warn ".env does not exist yet (created on a run without --check)"
else
  ok ".env exists"
  if [ -s secrets/internal_token ]; then ok "secrets present"
  else warn "secrets missing (generated on a run without --check)"; fi
fi

# Validate the settings a production install must change (docs/INSTALLATION.md).
if [ -f .env ] && [ "$MODE" = server ]; then
  for var in TEMPORA_SITE_ADDRESS TEMPORA_APP_ORIGIN TEMPORA_PREVIEW_SITE_ADDRESS TEMPORA_PREVIEW_ORIGIN \
             TEMPORA_MX_HOSTNAME TEMPORA_DOMAINS TEMPORA_ABUSE_EMAIL; do
    val="$(env_get "$var")"
    if [ -z "$val" ]; then
      fail "$var is empty in .env"; CONFIG_READY=0
    elif [[ "$val" == *example.* || "$val" == :* ]]; then
      fail "$var=$val is still the example value"; CONFIG_READY=0
    else
      ok "$var=$val"
    fi
  done
  [ "$(env_get TEMPORA_COOKIE_SECURE true)" = true ] || { fail "TEMPORA_COOKIE_SECURE must be true in production"; CONFIG_READY=0; }
  [ "$(env_get TEMPORA_DOMAIN_HEALTH_CHECKS true)" = true ] || warn "TEMPORA_DOMAIN_HEALTH_CHECKS should be true in production"

  site="$(env_get TEMPORA_SITE_ADDRESS)"; preview="$(env_get TEMPORA_PREVIEW_SITE_ADDRESS)"
  site_base="$(awk -F. '{print $(NF-1)"."$NF}' <<<"$site")"
  if [ -n "$preview" ] && [[ "$preview" == "$site_base" || "$preview" == *".$site_base" ]]; then
    fail "previews ($preview) must use a different registrable domain from the app ($site): docs/EMAIL_PREVIEW_SECURITY.md"
    CONFIG_READY=0
  fi
  if [ "$(env_get TEMPORA_VERSION dev)" = dev ]; then
    warn "TEMPORA_VERSION=dev: set a tag (e.g. $(date +%Y.%m.%d)) so older images stay available for rollback"
  fi

  # DNS (advisory: propagation can lag).
  if [ "$CONFIG_READY" = 1 ] && have dig; then
    ip="$(env_get TEMPORA_DOMAIN_PUBLIC_IPS | cut -d, -f1)"
    if [ -z "$ip" ] && have ip; then ip="$(ip -4 route get 1.1.1.1 2>/dev/null | sed -nE 's/.* src ([0-9.]+).*/\1/p')"; fi
    case "$ip" in 10.*|192.168.*|172.1[6-9].*|172.2[0-9].*|172.3[01].*|127.*|"") ip="" ;; esac
    mx="$(env_get TEMPORA_MX_HOSTNAME)"
    for host in "$site" "$preview" "$mx"; do
      a="$(dig +short A "$host" | tail -n1)"
      if [ -z "$a" ]; then warn "DNS: $host has no A record yet"
      elif [ -n "$ip" ] && [ "$a" != "$ip" ]; then warn "DNS: $host -> $a, but this server is $ip"
      else ok "DNS: $host -> $a"; fi
    done
    IFS=, read -r -a doms <<<"$(env_get TEMPORA_DOMAINS)"
    for d in "${doms[@]}"; do
      d="$(tr -d ' ' <<<"$d")"; [ -n "$d" ] || continue
      if grep -qi "[[:space:]]${mx}\.\?$" <<<"$(dig +short MX "$d")"; then ok "DNS: MX $d -> $mx"
      else warn "DNS: MX for $d does not point to $mx yet (docs/DNS_SETUP.md)"; fi
    done
  fi
fi

# ---- 9. Start ---------------------------------------------------------------------
started=0
if [ "$CHECK_ONLY" = 0 ] && [ "$START" = 1 ]; then
  section "Start"
  if [ "$FAILURES" -gt 0 ]; then
    warn "not starting: fix the failures above and run the script again"
  elif [ "$CONFIG_READY" = 0 ]; then
    warn "not starting: edit $SCRIPT_DIR/.env (values marked FAIL above), then run the script again"
  elif confirm "Build and start Tempora now (profile $PROFILE)? The first build takes several minutes." y; then
    as_owner make up PROFILE="$PROFILE"
    info "waiting for all four services to become healthy"
    healthy=0
    for _ in $(seq 1 60); do
      states="$(as_owner docker compose -p tempora ps --format '{{.Health}}' 2>/dev/null || true)"
      if [ "$(grep -c '^healthy$' <<<"$states" || true)" -ge 4 ]; then healthy=1; break; fi
      sleep 5
    done
    as_owner make ps PROFILE="$PROFILE" || true
    if [ "$healthy" = 1 ]; then
      ok "all services healthy"
      base_url="http://localhost:$HTTP_PORT"
      # With a hostname Caddy redirects plain HTTP to HTTPS, so test the public origin.
      [ "$MODE" = server ] && base_url="$(env_get TEMPORA_APP_ORIGIN)"
      if TEMPORA_BASE_URL="$base_url" TEMPORA_HTTP_PORT="$HTTP_PORT" TEMPORA_SMTP_PORT="$SMTP_PORT" \
           sh deploy/scripts/smoke.sh | sed 's/^/         /'; then
        ok "smoke test passed"; started=1
      else
        fail "smoke test failed against $base_url: check DNS and the TLS certificate ('make logs'), docs/TROUBLESHOOTING.md"
      fi
    else
      fail "services not healthy after 5 minutes: run 'make logs' (docs/TROUBLESHOOTING.md)"
    fi
  fi
fi

# ---- Summary ----------------------------------------------------------------------
section "Summary"
if [ "$FAILURES" -eq 0 ]; then
  ok "no failures, $WARNINGS warning(s)"
else
  printf '  %s%d failure(s)%s, %d warning(s)\n' "$C_RED" "$FAILURES" "$C_RST" "$WARNINGS"
fi

if [ "$started" = 1 ]; then
  cat <<EOF

  Tempora is running. Next:
    cd $SCRIPT_DIR
    make admin ARGS="users add <name> --role=admin"   # prints a password once
  Then sign in at $(env_get TEMPORA_APP_ORIGIN)/admin and read docs/ADMIN_MANUAL.md.
  Back up ./secrets and .env somewhere safe (docs/BACKUP_AND_RESTORE.md).
EOF
fi

[ "$FAILURES" -eq 0 ] || exit 1
