#!/bin/sh
# Kindevai installer: downloads a release binary, verifies it and sets up a service. Linux/WSL2 and macOS.
#   curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane
#   curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --server https://kindevai.example.com
#   curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade   (or control-plane)
# Everything is in functions and main is the last line, so a truncated download runs nothing.
# KINDEV_INSTALL_{PROC,UNIT_DIR,STATE_DIR,CADDY_DIR,TTY,GROUP_FILE,POLKIT_DIR} exist for the tests (scripts/install.test.sh).
set -eu

REPO=tr1gl1de/kindevai
GITHUB=https://github.com
PROC=${KINDEV_INSTALL_PROC:-/proc}
UNIT_DIR=${KINDEV_INSTALL_UNIT_DIR:-/etc/systemd/system}
STATE_DIR=${KINDEV_INSTALL_STATE_DIR:-/var/lib}
CADDY_DIR=${KINDEV_INSTALL_CADDY_DIR:-/etc/caddy}
TTY=${KINDEV_INSTALL_TTY:-/dev/tty}
GROUP_FILE=${KINDEV_INSTALL_GROUP_FILE:-/etc/group}
POLKIT_DIR=${KINDEV_INSTALL_POLKIT_DIR:-/etc/polkit-1/rules.d}

COMPONENT='' VERSION='' BIN_DIR='' DATA_DIR='' SERVICE=1 REQUIRE_ATTESTATION=0 CI_WORKLOADS=0
SERVER='' TOKEN_FILE='' UPGRADE=0 DRY_RUN=0 ASSUME_YES=0
INSTALLED=0 CURRENT='' SAME=0 REPLACED=0 UNIT_BACKUP='' UNIT_CHANGED=0
HEALTH_SECONDS=${KINDEV_INSTALL_HEALTH_SECONDS:-15}
case $HEALTH_SECONDS in '' | *[!0-9]*) HEALTH_SECONDS=15 ;; esac
LISTEN='' PUBLIC_URL='' TRUSTED_PROXIES='' CADDY=''
TMP=''

# Colours only on a terminal and without NO_COLOR (https://no-color.org).
C_STEP='' C_OK='' C_WARN='' C_ERR='' C_OFF=''
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ]; then
  C_STEP=$(printf '\033[1;36m') C_OK=$(printf '\033[32m') C_WARN=$(printf '\033[33m') C_ERR=$(printf '\033[1;31m') C_OFF=$(printf '\033[0m')
fi
say() { printf '%s\n' "$*"; }
step() { printf '%s==>%s %s\n' "$C_STEP" "$C_OFF" "$*"; }
done_ok() { printf '%s%s%s\n' "$C_OK" "$*" "$C_OFF"; }
warn() { printf '%swarning:%s %s\n' "$C_WARN" "$C_OFF" "$*" >&2; }
die() {
  printf '%serror:%s %s\n' "$C_ERR" "$C_OFF" "$*" >&2
  exit 1
}
have() { command -v "$1" >/dev/null 2>&1; }
is_root() { [ "$(id -u)" = 0 ]; }

usage() {
  cat <<'EOF'
usage: install.sh control-plane|runner [options]

Common options:
  --version vX.Y.Z         install this release (default: the latest one)
  --bin-dir DIR            default: /usr/local/bin as root, ~/.local/bin otherwise
  --data-dir DIR           default: /var/lib/<name> as root, ~/.local/share/<name> otherwise
  --no-service             install the binary only
  --verify-attestation     fail unless `gh attestation verify` confirms the build provenance
  --upgrade                upgrade an existing installation in place (fails if there is none). An existing install is
                           detected and upgraded without it, too: current -> target, health check, automatic rollback
  --dry-run                download and verify, print the plan (and the service file changes); change nothing
  --yes, -y                do not ask before upgrading (for automation; no question is asked without a terminal)

control-plane:
  --listen ADDR:PORT       default 127.0.0.1:8080; keep it on loopback and put a reverse proxy in front
  --public-url URL         the https:// origin users and runners open
  --trusted-proxies CIDRS  proxies whose X-Forwarded-* headers are believed (default: none)
  --with-caddy DOMAIN      behind a Caddy on this host: loopback, https://DOMAIN, Caddy trusted. Adds a site file if
                           your Caddyfile imports conf.d, else prints it; never changes an existing file

runner:
  --server URL             enroll with this Control Plane; asks for the one-time token (input hidden)
  --token-file FILE        read the token from a file with mode 0600 instead
  --ci-workloads           Linux: also run CI workloads in Docker (ai-runner run --ci-workloads). Docker must be
                           installed; the system service joins the docker group, which is root-equivalent

As root the service runs as its own system user; otherwise as a systemd user service (launchd on macOS).
With systemd the runner can also be updated from the Dashboard ("Update agent"): it runs with --self-update and may
start only kindevai-runner-update.service, which installs the Control Plane's release from GitHub (SHA-256 verified)
and rolls back if the new agent does not connect. To opt out, set --self-update= (empty) in the runner's unit:
a removed flag comes back with the next upgrade.
Run the same command again (or with --upgrade) to upgrade. The previous binary is kept as <binary>.prev and comes back
when the new one fails its health check. The runner's service file is merged: Kindevai's settings are updated, your own
flags and settings are kept (previous file: <unit>.bak). The Control Plane's service file is kept as it is; the Control
Plane backs its database up to <data-dir>/backups before it applies migrations.
EOF
}

# Values end up in unit files: only characters that need no quoting there (no spaces, quotes, %, newlines).
safe() { # safe <what> <value>
  case $2 in
    '' | *[!A-Za-z0-9._:/,@+=~-]*)
      case $2 in
        *'['* | *']'*) case $(printf '%s' "$2" | tr -d '[]') in '' | *[!A-Za-z0-9._:/,@+=~-]*) ;; *) return 0 ;; esac ;;
      esac
      die "$1: empty, or contains characters that are not supported here"
      ;;
  esac
}

parse_args() {
  case ${1:-} in
    control-plane | runner) COMPONENT=$1 ;;
    -h | --help | help)
      usage
      exit 0
      ;;
    *)
      usage >&2
      exit 2
      ;;
  esac
  shift
  while [ $# -gt 0 ]; do
    case $1 in
      --token | --token=*)
        die "the enrollment token is never accepted as an argument (it would be visible in the shell history and the process list); enter it at the prompt or use --token-file"
        ;;
      --no-service) SERVICE=0 && shift && continue ;;
      --upgrade) UPGRADE=1 && shift && continue ;;
      --dry-run) DRY_RUN=1 && shift && continue ;;
      --yes | -y) ASSUME_YES=1 && shift && continue ;;
      --verify-attestation) REQUIRE_ATTESTATION=1 && shift && continue ;;
      --ci-workloads)
        [ "$COMPONENT" = runner ] || die "--ci-workloads is a runner option"
        CI_WORKLOADS=1 && shift && continue
        ;;
      -h | --help)
        usage
        exit 0
        ;;
      --version | --bin-dir | --data-dir) ;;
      --listen | --public-url | --trusted-proxies | --with-caddy) [ "$COMPONENT" = control-plane ] || die "$1 is a control-plane option" ;;
      --server | --token-file) [ "$COMPONENT" = runner ] || die "$1 is a runner option" ;;
      *) die "unknown option (see --help); options take their value as a separate word" ;;
    esac
    if [ $# -lt 2 ] || [ -z "$2" ]; then die "$1 needs a value"; fi
    case $1 in
      --version) VERSION=$2 ;;
      --bin-dir) BIN_DIR=$2 ;;
      --data-dir) DATA_DIR=$2 ;;
      --listen) LISTEN=$2 ;;
      --public-url) PUBLIC_URL=$2 ;;
      --trusted-proxies) TRUSTED_PROXIES=$2 ;;
      --with-caddy) CADDY=$2 ;;
      --server) SERVER=$2 ;;
      --token-file) TOKEN_FILE=$2 ;;
    esac
    shift 2
  done

  if [ -n "$VERSION" ]; then
    case $VERSION in v*) ;; *) VERSION=v$VERSION ;; esac
  fi
  if [ -n "$CADDY" ]; then
    case $CADDY in *[!A-Za-z0-9.-]* | [.-]*) die "--with-caddy needs a plain domain name, e.g. kindevai.example.com" ;; esac
    [ -z "$PUBLIC_URL" ] || die "--with-caddy sets the public URL itself; drop --public-url"
    LISTEN=${LISTEN:-127.0.0.1:8080}
    case $LISTEN in 127.*[!0-9.:]*) die "--listen: not a loopback address" ;; 127.*.*.*:* | localhost:* | '[::1]:'*) ;; *) die "--with-caddy needs --listen on loopback, e.g. 127.0.0.1:8080" ;; esac
    PUBLIC_URL=https://$CADDY
    TRUSTED_PROXIES=${TRUSTED_PROXIES:-127.0.0.1/32,::1/128}
  fi
  if [ -n "$LISTEN" ]; then
    safe --listen "$LISTEN"
    case $LISTEN in *:[0-9]*) ;; *) die "--listen must look like 127.0.0.1:8080" ;; esac
  fi
  if [ -n "$PUBLIC_URL" ]; then
    safe --public-url "$PUBLIC_URL"
    case $PUBLIC_URL in https://?* | http://?*) ;; *) die "--public-url must start with https://" ;; esac
  fi
  [ -z "$TRUSTED_PROXIES" ] || safe --trusted-proxies "$TRUSTED_PROXIES"
  if [ -n "$SERVER" ]; then
    safe --server "$SERVER"
    case $SERVER in https://?* | http://?*) ;; *) die "--server must be a URL such as https://kindevai.example.com" ;; esac
  fi
  [ -z "$TOKEN_FILE" ] || [ -r "$TOKEN_FILE" ] || die "cannot read the token file"
}

check_version() {
  [ "$(printf '%s\n' "$VERSION" | wc -l)" -eq 1 ] || die "not a release version (expected vX.Y.Z)"
  printf '%s\n' "$VERSION" | grep -Eqx 'v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?' ||
    die "not a release version (expected vX.Y.Z)"
}

detect_platform() {
  case $(uname -s) in
    Linux) OS=linux ;;
    Darwin) OS=darwin ;;
    *) die "unsupported operating system: $(uname -s) (releases exist for Linux/WSL2 and macOS)" ;;
  esac
  case $(uname -m) in
    x86_64 | amd64) ARCH=amd64 ;;
    aarch64 | arm64) ARCH=arm64 ;;
    *) die "unsupported CPU architecture: $(uname -m) (releases exist for amd64 and arm64)" ;;
  esac
}

set_paths() {
  case $COMPONENT in
    control-plane) BIN=ai-platform ARCHIVE=kindevai NAME=kindevai ;;
    runner) BIN=ai-runner ARCHIVE=kindevai-runner NAME=kindevai-runner ;;
  esac
  if [ "$OS" = darwin ] && [ "$COMPONENT" = runner ] && is_root; then
    die "on macOS install the runner as yourself, without sudo: it uses your own AI CLI logins"
  fi
  service_mode
  existing_paths
  if [ -z "$BIN_DIR" ]; then
    if is_root; then BIN_DIR=/usr/local/bin; else BIN_DIR=$HOME/.local/bin; fi
  fi
  if [ -z "$DATA_DIR" ]; then
    if is_root; then
      DATA_DIR=$STATE_DIR/$NAME
    else
      case ${XDG_DATA_HOME:-} in /*) DATA_DIR=$XDG_DATA_HOME/$NAME ;; *) DATA_DIR=$HOME/.local/share/$NAME ;; esac
    fi
  fi
  case $BIN_DIR in /*) ;; *) BIN_DIR=$PWD/$BIN_DIR ;; esac
  case $DATA_DIR in /*) ;; *) DATA_DIR=$PWD/$DATA_DIR ;; esac
  safe "the binary directory ($BIN_DIR)" "$BIN_DIR"
  safe "the data directory ($DATA_DIR)" "$DATA_DIR"
  EXE=$BIN_DIR/$BIN
  CLI_HOME=''
  if [ "$MODE" = system ] && [ "$COMPONENT" = runner ]; then CLI_HOME=$STATE_DIR/$NAME-home; fi
  [ "$MODE" != launchd ] || safe "your home directory ($HOME)" "$HOME"
  if [ -n "$UNIT" ] && [ -e "$UNIT" ] && [ -n "$LISTEN$PUBLIC_URL$TRUSTED_PROXIES" ]; then
    die "$UNIT already exists and is not overwritten: change the flags on its ExecStart line yourself, or remove it and run this again"
  fi
}

# How the service runs: system (root), user (systemd --user), launchd (macOS runner) or none; UNIT is its file.
service_mode() {
  MODE=none
  if [ "$SERVICE" = 1 ]; then
    if [ "$OS" = darwin ]; then
      [ "$COMPONENT" = control-plane ] || MODE=launchd
    elif is_root; then
      ! systemctl show-environment >/dev/null 2>&1 || MODE=system
    else
      ! systemctl --user show-environment >/dev/null 2>&1 || MODE=user
    fi
  fi
  case $MODE in
    system) UNIT=$UNIT_DIR/$NAME.service ;;
    user) UNIT=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/$NAME.service ;;
    launchd) UNIT=$HOME/Library/LaunchAgents/io.kindevai.runner.plist ;;
    none) UNIT='' ;;
  esac
}

# unit_lines <unit>: its lines without comments, lines continued with a backslash joined as systemd does (KIN-255).
unit_lines() {
  sed -e '/^[[:space:]]*[#;]/d' "$1" | sed -e ':a' -e '/\\$/{' -e '$!N' -e 's/[[:space:]]*\\\n[[:space:]]*/ /' -e 'ta' -e 's/[[:space:]]*\\$//' -e '}'
}

# An existing systemd unit names the installed binary and data directory: an upgrade without --bin-dir/--data-dir
# uses those (only plain paths; anything else falls back to the defaults). Paths given as options are kept as they are.
existing_paths() {
  case $MODE in system | user) ;; *) return 0 ;; esac
  [ -f "$UNIT" ] || return 0
  line=$(unit_lines "$UNIT" | sed -n 's/^ExecStart=//p' | grep -v '^[[:space:]]*$' | tail -n 1)
  set -f # split the line into words, never expand globs from it
  # shellcheck disable=SC2086 # split the ExecStart line into words on purpose
  set -- $line
  set +f
  unit_bin='' unit_data=''
  case ${1:-} in */"$BIN") unit_bin=${1%/*} ;; esac
  while [ $# -gt 0 ]; do
    case $1 in
      --data-dir)
        [ -n "$unit_data" ] || unit_data=${2:-}
        shift
        ;;
      --data-dir=*) [ -n "$unit_data" ] || unit_data=${1#--data-dir=} ;;
    esac
    [ $# -eq 0 ] || shift
  done
  if [ -z "$BIN_DIR" ] && plain_dir "$unit_bin"; then BIN_DIR=$unit_bin; fi
  if [ -z "$DATA_DIR" ] && plain_dir "$unit_data"; then DATA_DIR=$unit_data; fi
}

# plain_dir <path>: an absolute path without .. that is not / or a top-level system directory.
plain_dir() {
  case $1 in
    / | /bin | /boot | /dev | /etc | /lib | /lib64 | /proc | /root | /run | /sbin | /sys | /usr | /var | /home | /tmp) return 1 ;;
    */../* | */.. | */./* | */.) return 1 ;;
    /*) return 0 ;;
  esac
  return 1
}

# bin_version <binary>: the release it reports (`ai-runner version` prints "ai-runner X.Y.Z os/arch", `ai-platform
# version` "X.Y.Z"); "" when it does not run.
bin_version() {
  "$1" version 2>/dev/null | awk 'NR == 1 { v = ($1 == "ai-runner" || $1 == "ai-platform") ? $2 : $1; print v }' |
    tr -cd 'A-Za-z0-9.+-'
}

fetch() { curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 -o "$2" "$1"; }

# The installed release, if any ("" when there is no binary or it does not say).
detect_installed() {
  [ -x "$EXE" ] || { [ -z "$UNIT" ] || [ ! -e "$UNIT" ] || INSTALLED=1; return 0; }
  INSTALLED=1
  CURRENT=$(bin_version "$EXE") || CURRENT=''
}

resolve_version() {
  if [ -z "$VERSION" ]; then
    latest=$(curl -fsSLI --proto '=https' --proto-redir '=https' -o /dev/null -w '%{url_effective}' "$GITHUB/$REPO/releases/latest") ||
      die "cannot reach $GITHUB/$REPO/releases/latest; check the network or the proxy settings"
    case $latest in
      */releases/tag/v*) VERSION=${latest##*/} ;;
      *) die "no Kindevai release is published yet ($GITHUB/$REPO/releases). Build from source instead: git clone $GITHUB/$REPO && cd kindevai && make build" ;;
    esac
  fi
  check_version
}

sha256() {
  if have sha256sum; then
    sha256sum "$1" | cut -d' ' -f1
  elif have shasum; then
    shasum -a 256 "$1" | cut -d' ' -f1
  else
    die "neither sha256sum nor shasum is available: cannot verify the download"
  fi
}

download() {
  file=${ARCHIVE}_${VERSION#v}_${OS}_${ARCH}.tar.gz
  base=$GITHUB/$REPO/releases/download/$VERSION
  say "Downloading Kindevai $COMPONENT $VERSION ($OS/$ARCH)"
  fetch "$base/SHA256SUMS" "$TMP/SHA256SUMS" || die "release $VERSION was not found at $GITHUB/$REPO/releases"
  fetch "$base/$file" "$TMP/$file" || die "release $VERSION has no $file"
  want=$(awk -v f="$file" '$2 == f || $2 == "*" f { print $1; exit }' "$TMP/SHA256SUMS")
  [ -n "$want" ] || die "$file is not listed in SHA256SUMS; refusing to install it"
  [ "$(sha256 "$TMP/$file")" = "$want" ] || die "checksum mismatch for $file; refusing to install it"
  verify_attestation "$TMP/$file"
  mkdir "$TMP/x"
  tar -xzf "$TMP/$file" -C "$TMP/x"
  if [ ! -f "$TMP/x/$BIN" ] || [ -L "$TMP/x/$BIN" ]; then die "$file does not contain $BIN"; fi
}

# An older gh (Ubuntu's 2.45.0) has no `attestation` command; its help says whether the flag we rely on exists.
gh_can_attest() { gh attestation verify --help 2>/dev/null | grep -q -e '--signer-workflow'; }

# The checksums come from the same place as the archive, so provenance is the stronger check: when the GitHub CLI can
# verify it, a failure is fatal. gh's own output is never passed on as it is (it may be a usage text).
verify_attestation() {
  missing=''
  if ! have gh; then
    missing='needs the GitHub CLI, logged in: https://cli.github.com, then gh auth login'
  elif ! gh_can_attest; then
    missing='needs a newer GitHub CLI: the installed gh is too old; update it from https://cli.github.com'
  elif ! gh auth status >/dev/null 2>&1; then
    missing='needs the GitHub CLI to be logged in: gh auth login'
  fi
  if [ -n "$missing" ]; then
    [ "$REQUIRE_ATTESTATION" = 0 ] || die "--verify-attestation $missing"
    say "Checksum verified (build provenance was not checked: that $missing)"
    return
  fi
  if gh attestation verify "$1" --repo "$REPO" --signer-workflow "$REPO/.github/workflows/release.yml" >/dev/null 2>"$TMP/gh-error"; then
    say "Checksum and build provenance verified"
    return
  fi
  reason=$(awk 'NF { print substr($0, 1, 300); exit }' "$TMP/gh-error" | tr -cd '[:print:]')
  # Only errors known to come from the network or the API; anything else (a 404 means "no attestation") is a failed check.
  if grep -qE -e 'error connecting to ' -e '(Get|Post) "https?://' -e 'HTTP (401|403|429|5[0-9][0-9])' \
    -e 'returned status code (429|5[0-9][0-9])' -e 'initialization may have failed' \
    -e 'no valid Sigstore verifiers could be initialized' -e 'failed to create TUF client' "$TMP/gh-error"; then
    die "GitHub could not be asked for the build provenance, so nothing was installed (gh: $reason). Check the network or proxy, \`gh auth status\` and https://www.githubstatus.com, then run this again"
  fi
  die "the build provenance could not be verified; refusing to install it (gh: ${reason:-no details})"
}

install_binary() {
  if [ "$SAME" = 1 ]; then
    say "$EXE is already $VERSION"
    return
  fi
  mkdir -p "$BIN_DIR" 2>/dev/null || true
  [ -w "$BIN_DIR" ] || die "cannot write to $BIN_DIR; choose another --bin-dir"
  cp "$TMP/x/$BIN" "$EXE.new"
  chmod 0755 "$EXE.new"
  # A binary that does not run here (wrong build, damaged) never replaces a working one. It runs from the binary
  # directory, not from a temporary one that may be mounted noexec.
  if ! "$EXE.new" version >/dev/null 2>&1; then
    rm -f "$EXE.new"
    die "the downloaded $BIN $VERSION does not run on this machine; nothing was changed"
  fi
  got=$(bin_version "$EXE.new")
  [ "$got" = "${VERSION#v}" ] || warn "the downloaded $BIN reports version '$got', expected ${VERSION#v}"
  if [ -f "$EXE" ] && [ ! -L "$EXE" ]; then
    cp -p "$EXE" "$EXE.prev" # kept for the rollback (and by hand: mv <bin>.prev <bin>)
    REPLACED=1
  fi
  mv -f "$EXE.new" "$EXE" # a rename, so a running binary can be replaced
  say "Installed $EXE"
  case ":$PATH:" in *":$BIN_DIR:"*) ;; *) warn "$BIN_DIR is not on your PATH; add it: export PATH=\"$BIN_DIR:\$PATH\"" ;; esac
}

sysctl_hint() { warn "$1. Fix: echo '$2' | sudo tee /etc/sysctl.d/60-kindevai-userns.conf && sudo sysctl --system"; }
proc_is() { [ -r "$PROC/$1" ] && [ "$(cat "$PROC/$1")" = "$2" ]; }

check_runner_prerequisites() {
  found=0
  have git || { found=1 && warn "git is not installed; the runner needs it"; }
  have claude || have codex || say "Note: no AI CLI (claude, codex) on the PATH yet"
  if [ "$OS" = darwin ]; then
    say "Note: strict egress (the CLI sandbox) is Linux/WSL2 only"
    return 0
  fi
  kernel=$(uname -r)
  major=${kernel%%.*}
  minor=${kernel#*.}
  minor=${minor%%[!0-9]*}
  case $major$minor in
    '' | *[!0-9]*) ;;
    *)
      if [ "$major" -lt 5 ] || { [ "$major" -eq 5 ] && [ "$minor" -lt 12 ]; }; then
        found=1
        warn "kernel $kernel is older than 5.12, so strict egress is unavailable; upgrade it (WSL2: wsl --update)"
      fi
      ;;
  esac
  if ! have nft && [ ! -x /usr/sbin/nft ] && [ ! -x /sbin/nft ]; then
    found=1
    warn "nft is missing (strict egress needs it). Fix: sudo apt install nftables (or dnf/pacman)"
  fi
  if proc_is sys/kernel/apparmor_restrict_unprivileged_userns 1; then
    found=1
    sysctl_hint "AppArmor restricts unprivileged user namespaces (strict egress needs them)" kernel.apparmor_restrict_unprivileged_userns=0
  fi
  if proc_is sys/kernel/unprivileged_userns_clone 0; then
    found=1
    sysctl_hint "unprivileged user namespaces are disabled (strict egress needs them)" kernel.unprivileged_userns_clone=1
  fi
  if proc_is sys/user/max_user_namespaces 0; then
    found=1
    sysctl_hint "user namespaces are disabled (strict egress needs them)" user.max_user_namespaces=15000
  fi
  if grep -qi microsoft "$PROC/version" 2>/dev/null && ! systemctl show-environment >/dev/null 2>&1; then
    found=1
    warn "WSL2 without systemd. Fix: put [boot] systemd=true into /etc/wsl.conf, then run: wsl --shutdown"
  fi
  [ "$found" = 1 ] || say "Runner prerequisites: ok"
}

# The system user a root-installed service runs as, owning the data directory (and the runner's separate CLI home).
ensure_user() {
  for d in "$DATA_DIR" ${CLI_HOME:+"$CLI_HOME"}; do
    [ ! -L "$d" ] || die "$d is a symbolic link; use a real directory"
    if [ -d "$d" ] && [ -n "$(ls -A "$d")" ] && [ "$(dir_owner "$d")" != "$(id -u "$NAME" 2>/dev/null || echo none)" ]; then
      die "$d is in use and does not belong to the user $NAME; choose another --data-dir"
    fi
  done
  if ! id "$NAME" >/dev/null 2>&1; then
    useradd --system --user-group --home-dir "${CLI_HOME:-$DATA_DIR}" --shell /usr/sbin/nologin "$NAME"
  fi
  for d in "$DATA_DIR" ${CLI_HOME:+"$CLI_HOME"}; do
    if [ ! -d "$d" ] || [ -z "$(ls -A "$d")" ]; then
      mkdir -p "$d"
      chmod 0700 "$d"
      chown -h "$NAME:$NAME" "$d"
    fi
  done
}

# shellcheck disable=SC2012 # stat differs between GNU and BSD; only the numeric owner column is used
dir_owner() { ls -nd "$1" | awk '{ print $3 }'; }

ctl() { if [ "$MODE" = user ]; then systemctl --user "$@"; else systemctl "$@"; fi; }

start_service() {
  if [ "$MODE" = launchd ]; then
    launchctl bootout "gui/$(id -u)/io.kindevai.runner" 2>/dev/null || true
    tries=0 # bootout finishes in the background, and bootstrap fails until it has
    until launchctl bootstrap "gui/$(id -u)" "$UNIT" 2>/dev/null; do
      tries=$((tries + 1))
      [ "$tries" -lt 10 ] || die "launchd did not start the runner; try: launchctl bootstrap gui/$(id -u) $UNIT"
      sleep 1
    done
    return
  fi
  ctl daemon-reload
  ctl enable "$NAME"
  ctl restart "$NAME"
  [ "$MODE" != user ] || say "To keep it running without an open session: sudo loginctl enable-linger \"\$(id -un)\""
}

# merge_unit <existing> <template>: the template with the operator's own settings carried over (KIN-234). Kindevai
# manages the keys in `managed` (the template wins), After=/Wants=/SupplementaryGroups= are unions, the ExecStart keeps
# every flag of the existing line and gains the template's missing ones (--data-dir only when it has none), Environment=
# variables and every other key keep the existing value; keys only the existing file has are added at the end of their
# section. Comments come from the template.
merge_unit() {
  { echo '#'; unit_lines "$1"; } | awk -v exe="$EXE" '
    function key(l, i) { i = index(l, "="); return i ? substr(l, 1, i - 1) : "" }
    function val(l) { return substr(l, index(l, "=") + 1) }
    function envname(v, i) { sub(/^"/, "", v); i = index(v, "="); return i ? substr(v, 1, i - 1) : v }
    function has(list, w, n, a, i) { n = split(list, a, " "); for (i = 1; i <= n; i++) if (a[i] == w) return 1; return 0 }
    function exec(nl, ol, n, o, nt, ot, i, r, out, seen, f) {
      if (ol == "") return nl
      n = split(val(nl), nt, " "); o = split(val(ol), ot, " ")
      for (r = 1; r <= o && ot[r] != "run"; r++) ;
      if (r > o) { print "warning: the existing ExecStart has no run command; using the template" > "/dev/stderr"; return nl }
      out = "ExecStart=" exe " run"
      for (i = r + 1; i <= o; i++) { out = out " " ot[i]; f = ot[i]; sub(/=.*/, "", f); seen[f] = 1 }
      for (i = 1; i <= n && nt[i] != "run"; i++) ;
      for (i++; i <= n; i++) {
        if (nt[i] == "--data-dir") { if (!("--data-dir" in seen)) out = out " --data-dir " nt[i + 1]; i++; continue }
        f = nt[i]; sub(/=.*/, "", f)
        if (!(nt[i] in seen) && !(f in seen)) out = out " " nt[i] # --flag=value: one flag, whatever the value
      }
      return out
    }
    function union(nl, ol, k, out, n, a, i) {
      gsub(/\n[^=]*=/, " ", ol) # the key may be given on several lines
      out = nl; n = split(val(ol), a, " ")
      for (i = 1; i <= n; i++) if (!has(val(out), a[i])) out = out " " a[i]
      return out
    }
    function blanks() { while (pend > 0) { print ""; pend-- } }
    function flush(s, i, e, n) {
      for (i = 1; i <= cnt[s]; i++) {
        e = ord[s, i]
        if (e ~ /^Environment:/) { n = substr(e, 13); if (!((s, n) in uenv)) print oenv[s, n] }
        else if (!((s, e) in used)) print old[s, e]
      }
    }
    BEGIN {
      split("Description Documentation Type Restart RestartSec RestartPreventExitStatus KillMode TimeoutStopSec UMask " \
        "NoNewPrivileges PrivateTmp ProtectSystem ProtectKernelTunables ProtectKernelModules ProtectControlGroups " \
        "RestrictSUIDSGID LockPersonality StateDirectory StateDirectoryMode WantedBy", m, " ")
      for (i in m) managed[m[i]] = 1
    }
    FNR == NR {
      if ($0 ~ /^\[.*\]$/) { sec = $0; if (!(sec in osec)) { osec[sec] = 1; secs[++nsecs] = sec }; next }
      if ($0 ~ /^[ \t]*([#;]|$)/) next
      k = key($0); if (k == "") next
      if (k == "Environment") { n = envname(val($0)); if (!((sec, n) in oenv)) ord[sec, ++cnt[sec]] = "Environment:" n; oenv[sec, n] = $0; next }
      if (k == "ExecStart" && val($0) != "") lastexec[sec] = $0 # "ExecStart=" alone resets the list
      if (!((sec, k) in old)) { ord[sec, ++cnt[sec]] = k; old[sec, k] = $0 } else old[sec, k] = old[sec, k] "\n" $0
      next
    }
    FNR == 1 { sec = "" } # the template starts
    /^\[.*\]$/ { if (sec != "") flush(sec); blanks(); sec = $0; nsec[sec] = 1; print; next }
    /^[ \t]*$/ { pend++; next }
    { blanks() }
    /^[ \t]*[#;]/ { print; next }
    {
      k = key($0)
      if (k == "") { print; next }
      if (k == "Environment") { n = envname(val($0)); uenv[sec, n] = 1; print (((sec, n) in oenv) ? oenv[sec, n] : $0); next }
      used[sec, k] = 1
      if (k == "ExecStart") { print exec($0, lastexec[sec]); next }
      if ((k in managed) || !((sec, k) in old)) { print; next }
      if (k == "After" || k == "Wants" || k == "SupplementaryGroups") { print union($0, old[sec, k]); next }
      print old[sec, k]
    }
    END {
      if (sec != "") flush(sec)
      for (i = 1; i <= nsecs; i++) if (!(secs[i] in nsec)) { print ""; print secs[i]; flush(secs[i]) }
    }
  ' - "$2"
}

# The settings of a unit file, without comments, blank lines or order: two files with the same settings are the same.
unit_settings() { grep -v -e '^[[:space:]]*[#;]' -e '^[[:space:]]*$' "$1" | sort; }

# install_runner_unit <template>: a new unit is written; an existing one is merged (unchanged settings: untouched).
install_runner_unit() {
  if [ ! -e "$UNIT" ]; then
    if [ "$DRY_RUN" = 1 ]; then say "Would write $UNIT"; else write_unit <"$1"; fi
    return
  fi
  if [ -s "$UNIT" ]; then merge_unit "$UNIT" "$1" >"$TMP/merged"; else cp "$1" "$TMP/merged"; fi
  if [ "$(unit_settings "$UNIT")" = "$(unit_settings "$TMP/merged")" ]; then
    say "$UNIT is up to date"
    return
  fi
  if [ "$DRY_RUN" = 1 ]; then
    say "Would update $UNIT (Kindevai's settings; yours are kept):"
    if have diff; then diff -u "$UNIT" "$TMP/merged" | sed -n '3,$p'; else cat "$TMP/merged"; fi
    return
  fi
  UNIT_BACKUP=$UNIT.bak
  cp -p "$UNIT" "$UNIT_BACKUP"
  cp "$TMP/merged" "$UNIT"
  chmod 0644 "$UNIT"
  UNIT_CHANGED=1
  say "Updated $UNIT (Kindevai's settings; your flags and settings were kept; previous file: $UNIT_BACKUP)"
  self_update_notice "$UNIT_BACKUP" "$UNIT"
}

# KIN-259: the merge opts a runner unit from before KIN-232 in to agent updates from the Dashboard; say so, once.
self_update_notice() {
  grep '^ExecStart=' "$1" | grep -q -- ' --self-update' && return 0
  flag=$(grep '^ExecStart=' "$2" | grep -o -- '--self-update=[a-z]*') || return 0
  say "Note: $2: opted in to agent updates from the Dashboard ($flag). The Owner can then install the Control"
  say "  Plane's release on this server (GitHub releases only, SHA-256 verified, rolled back if the new agent does not"
  say "  connect). To opt out, set --self-update= (empty) on its ExecStart and restart the runner."
}

write_unit() { # stdin -> $UNIT; an existing file is kept as it is
  mkdir -p "$(dirname "$UNIT")"
  if [ -e "$UNIT" ]; then
    cat >/dev/null
    say "Kept the existing $UNIT"
  else
    cat >"$TMP/unit"
    cp "$TMP/unit" "$UNIT"
    chmod 0644 "$UNIT"
    say "Wrote $UNIT"
  fi
}

# The CI workloads opt-in (KIN-208, KIN-210): the flag, start after Docker (so the agent stops its runners before
# Docker on a shutdown) and, for the system user, the docker group. KIN-216: always restarted (the schedule and the
# governor run on the node), and TimeoutStopSec leaves the agent's 60 s runner stop (the variable) plus 30 s.
# merge_unit brings all of it into an existing unit.
ci_unit() {
  if [ "$CI_WORKLOADS" = 1 ]; then
    awk -v sys="$([ "$MODE" = system ] && echo 1)" '
      /^ExecStart=/ { print $0 " --ci-workloads"; next }
      /^After=/ { print $0 " docker.service"; next }
      /^Restart=/ { print "Restart=always"; next }
      /^TimeoutStopSec=/ { print "TimeoutStopSec=90s"; print "Environment=KINDEV_RUNNER_SHUTDOWN_GRACE=60s"; next }
      /^Group=/ && sys { print; print "SupplementaryGroups=docker"; next }
      { print }'
  else
    cat
  fi
}

# polkit reads JavaScript .rules files from 0.106 on; 0.105 (Ubuntu 22.04, Debian 11) only reads .pkla, which cannot
# restrict a rule to single units, so there the installer writes none. Versions after 0.120 are plain numbers (121, …).
polkit_version() { pkaction --version 2>/dev/null | awk '{ print $NF }'; }
polkit_old() {
  case $(polkit_version) in
    0.[0-9] | 0.[0-9][0-9] | 0.10[0-5]) return 0 ;;
  esac
  return 1
}

check_polkit() {
  [ "$MODE" = system ] && polkit_old || return 0
  warn "polkit $(polkit_version) is older than 0.106 and ignores the installer's rules: agent updates from the Dashboard are not enabled (upgrade with install.sh instead; an existing --self-update=system would fail, set --self-update= (empty) on the runner's ExecStart)"
  [ "$CI_WORKLOADS" = 0 ] ||
    warn "without polkit 0.106 the runner also cannot manage its CI runner slices: CI workloads need a newer system (e.g. Ubuntu 24.04 or Debian 12)"
}

# KIN-213: the system runner user manages the CI runners' systemd slices (kindevai-ghr*.slice: limits, start, stop)
# without root. The rule allows only those verbs on those units, for that user; nothing else changes.
ci_polkit() {
  [ "$CI_WORKLOADS" = 1 ] && [ "$MODE" = system ] || return 0
  ! polkit_old || return 0
  rule=$POLKIT_DIR/50-kindevai-runner-slices.rules
  mkdir -p "$POLKIT_DIR"
  cat >"$TMP/polkit" <<EOF
// Written by the Kindevai installer (KIN-213): $NAME may set limits on, start and stop the CI runner slices.
polkit.addRule(function (action, subject) {
  if (action.id === "org.freedesktop.systemd1.manage-units" && subject.user === "$NAME") {
    var unit = action.lookup("unit") || "";
    var verb = action.lookup("verb") || "";
    if (/^kindevai-ghr(-[a-z0-9]{1,32})?\\.slice\$/.test(unit) &&
        (verb === "set-property" || verb === "start" || verb === "stop")) {
      return polkit.Result.YES;
    }
  }
});
EOF
  cp "$TMP/polkit" "$rule"
  chmod 0644 "$rule"
  say "Wrote $rule (the runner manages its CI slices without root)"
}

# KIN-232: updates from the Dashboard. The runner's unit opts in (ai-runner run --self-update=system|user); the runner
# may only start this oneshot unit, which runs `ai-runner self-update` (as root for a system install): GitHub release
# only, SHA-256 verified, rolled back if the new agent does not connect. Kindevai manages the file. A release without
# the template (before KIN-232) installs none. To opt out, set --self-update= (empty) on the runner's ExecStart: the
# merge keeps it (a removed flag would come back from the template).
update_unit_file() { echo "$(dirname "$UNIT")/$NAME-update.service"; }
same_file() { [ -f "$1" ] && [ "$(cat "$1")" = "$(cat "$2")" ]; } # cmp is not on every minimal system

update_unit() {
  u=$TMP/x/deploy/runner
  case $MODE in
    system) sed -e "s#^ExecStart=/usr/local/bin/ai-runner self-update --data-dir /var/lib/kindevai-runner #ExecStart=$EXE self-update --data-dir $DATA_DIR #" "$u/kindevai-runner-update.service" ;;
    user) sed -e "s#^ExecStart=%h/.local/bin/ai-runner self-update --data-dir %h/.local/share/kindevai-runner #ExecStart=$EXE self-update --data-dir $DATA_DIR #" "$u/kindevai-runner-update-user.service" ;;
  esac
}

install_update_unit() {
  case $MODE in system | user) ;; *) return 0 ;; esac
  [ -f "$TMP/x/deploy/runner/kindevai-runner-update.service" ] || return 0
  file=$(update_unit_file)
  update_unit >"$TMP/update-unit"
  if [ "$DRY_RUN" = 1 ]; then
    if ! same_file "$file" "$TMP/update-unit"; then say "Would write $file (agent updates from the Dashboard)"; fi
    return 0
  fi
  if ! same_file "$file" "$TMP/update-unit"; then
    mkdir -p "$(dirname "$file")"
    cp "$TMP/update-unit" "$file"
    chmod 0644 "$file"
    say "Wrote $file (agent updates from the Dashboard)"
    ctl daemon-reload || true
  fi
  update_polkit
}

# KIN-232: the system runner user may start the update unit, and nothing else: one verb on one unit, for that user.
update_polkit() {
  [ "$MODE" = system ] || return 0
  ! polkit_old || return 0
  rule=$POLKIT_DIR/50-kindevai-runner-update.rules
  mkdir -p "$POLKIT_DIR"
  cat >"$TMP/polkit-update" <<EOF
// Written by the Kindevai installer (KIN-232): $NAME may start $NAME-update.service (agent updates from the
// Dashboard), nothing else. The update unit verifies the release itself; the runner only asks for it.
polkit.addRule(function (action, subject) {
  if (action.id === "org.freedesktop.systemd1.manage-units" && subject.user === "$NAME" &&
      action.lookup("unit") === "$NAME-update.service" && action.lookup("verb") === "start") {
    return polkit.Result.YES;
  }
});
EOF
  if same_file "$rule" "$TMP/polkit-update"; then return 0; fi
  cp "$TMP/polkit-update" "$rule"
  chmod 0644 "$rule"
  say "Wrote $rule (the runner may start its update unit)"
}

runner_unit() {
  u=$TMP/x/deploy/runner
  case $MODE in
    system) sed -e "s#/usr/local/bin/ai-runner run --data-dir /var/lib/kindevai-runner#$EXE run --data-dir $DATA_DIR#" "$u/kindevai-runner.service" |
      sed -e "s#^Environment=KINDEV_RUNNER_CLI_HOME=.*#Environment=KINDEV_RUNNER_CLI_HOME=$CLI_HOME#" |
      if polkit_old; then sed -e 's/ --self-update=system//'; else cat; fi ;; # it may not start the update unit
    user) sed -e "s#%h/.local/bin/ai-runner run --data-dir %h/.local/share/kindevai-runner#$EXE run --data-dir $DATA_DIR#" "$u/kindevai-runner-user.service" ;;
    launchd)
      mkdir -p "$HOME/Library/Logs"
      sed -e "s#<string>/usr/local/bin/ai-runner</string>#<string>$EXE</string>#" \
        -e "s#/Users/YOUR_USER/.local/share/kindevai-runner#$DATA_DIR#" -e "s#/Users/YOUR_USER#$HOME#g" \
        -e "s#YOUR_USER#your user name#g" "$u/io.kindevai.runner.plist"
      ;;
  esac
}

# As the service user: its own HOME, no environment of root's except the proxy, and a directory it can read.
as_service_user() {
  if [ "$MODE" = system ]; then
    (cd / && runuser -u "$NAME" -- env -i HOME="$CLI_HOME" PATH="$PATH" TERM="${TERM:-dumb}" \
      HTTPS_PROXY="${HTTPS_PROXY:-${https_proxy:-}}" NO_PROXY="${NO_PROXY:-${no_proxy:-}}" "$@")
  else
    "$@"
  fi
}

# Before the download and the token prompt: any HTTP answer will do, ai-runner checks the rest. An enrolled runner
# ignores --server, so its upgrade does not depend on the Control Plane.
check_server() {
  [ -n "$SERVER" ] && [ ! -e "$DATA_DIR/config.json" ] || return 0
  host=$(printf '%s' "${SERVER#*://}" | tr '[:upper:]' '[:lower:]')
  host=${host%%/*}
  loopback=0
  case $host in
    localhost | localhost:* | '[::1]' | '[::1]:'*) loopback=1 ;;
    127.*[!0-9.:]*) ;;
    127.*) loopback=1 ;;
  esac
  # ai-runner connects to the Control Plane directly, never through HTTP(S)_PROXY: so does this check.
  if cause=$(curl -gsS --noproxy '*' --max-time 30 -o /dev/null "${SERVER%/}/api/health" 2>&1); then return 0; fi
  cause=$(printf '%s\n' "$cause" | head -n 1)
  hint='Check the address, and that the Control Plane is running and reachable from this machine'
  [ "$loopback" = 0 ] ||
    hint="$host means this very machine: start the Control Plane here or, if it runs elsewhere, pass its public URL (--server https://...)"
  die "cannot reach the Control Plane at $SERVER ($cause). $hint"
}

# The token goes from the terminal or the file straight to ai-runner; this script never reads it.
enroll() {
  if [ -n "$TOKEN_FILE" ] && [ "$MODE" = system ]; then
    case $(ls -Lld "$TOKEN_FILE") in
      -r[w-]-------*) ;;
      *) die "the token file must be readable by its owner only: chmod 600 it" ;;
    esac
    as_service_user "$EXE" enroll --server "$SERVER" --data-dir "$DATA_DIR" <"$TOKEN_FILE"
  elif [ -n "$TOKEN_FILE" ]; then
    "$EXE" enroll --server "$SERVER" --data-dir "$DATA_DIR" --token-file "$TOKEN_FILE"
  elif (: <"$TTY") 2>/dev/null; then
    as_service_user "$EXE" enroll --server "$SERVER" --data-dir "$DATA_DIR" <"$TTY"
  else
    die "no terminal to ask for the token; save it to a file with mode 0600 and pass --token-file"
  fi
}

unit_has_ci() { [ -n "$UNIT" ] && [ -f "$UNIT" ] && grep -q -- '--ci-workloads' "$UNIT"; }

# Before anything is downloaded, replaced or enrolled (the token works once): can this host run CI workloads, asked for
# now or by the existing unit?
check_ci_workloads() {
  [ "$COMPONENT" = runner ] || return 0
  [ "$CI_WORKLOADS" = 1 ] || unit_has_ci || return 0
  [ "$OS" = linux ] || die "--ci-workloads needs Linux"
  have docker || die "--ci-workloads needs Docker; install it first (e.g. sudo apt-get install docker.io)"
  if [ "$MODE" = system ] && ! grep -q '^docker:' "$GROUP_FILE"; then die "--ci-workloads: there is no docker group"; fi
}

# The runner's unit template in $TMP/runner-unit. An existing unit with --ci-workloads keeps it (KIN-234).
runner_template() {
  if unit_has_ci && [ "$CI_WORKLOADS" = 0 ]; then
    say "Keeping --ci-workloads of the existing $UNIT"
    CI_WORKLOADS=1
  fi
  runner_unit | ci_unit >"$TMP/runner-unit"
}

# Whether the service is up (launchd: loaded, it keeps the process alive itself).
service_active() {
  if [ "$MODE" = launchd ]; then
    launchctl print "gui/$(id -u)/io.kindevai.runner" >/dev/null 2>&1
  else
    ctl is-active --quiet "$NAME"
  fi
}

# After a restart: the service stays active and systemd does not restart it for HEALTH_SECONDS.
runner_healthy() {
  case $MODE in system | user) ;; *) return 0 ;; esac
  before=$(ctl show -p NRestarts --value "$NAME" 2>/dev/null) || before=''
  i=0
  while [ "$i" -lt "$HEALTH_SECONDS" ]; do
    sleep 1
    i=$((i + 1))
  done
  ctl is-active --quiet "$NAME" || return 1
  after=$(ctl show -p NRestarts --value "$NAME" 2>/dev/null) || after=''
  [ "$before" = "$after" ]
}

rollback_runner() {
  if [ "$MODE" = user ]; then logs='journalctl --user'; else logs='journalctl'; fi
  if [ "$REPLACED" = 0 ] && [ -z "$UNIT_BACKUP" ]; then
    die "the runner did not stay up after the restart and there is nothing to roll back; see: $logs -u $NAME"
  fi
  warn "the new runner did not stay up; rolling back"
  [ "$REPLACED" = 0 ] || mv -f "$EXE.prev" "$EXE"
  [ -z "$UNIT_BACKUP" ] || cp -p "$UNIT_BACKUP" "$UNIT"
  ctl daemon-reload || true
  if ctl restart "$NAME" && runner_healthy; then
    die "the upgrade to $VERSION failed and was rolled back to ${CURRENT:-the previous version}, which is running; see: $logs -u $NAME"
  fi
  die "the upgrade to $VERSION failed and was rolled back to ${CURRENT:-the previous version}, but that does not stay up either; see: $logs -u $NAME"
}

setup_runner() {
  check_runner_prerequisites
  runner_template
  check_polkit
  [ "$MODE" != system ] || ensure_user
  enrolled_now=0 unit_new=0 first_start=0
  [ -z "$UNIT" ] || [ -e "$UNIT" ] || unit_new=1
  if [ -e "$DATA_DIR/config.json" ]; then
    [ -z "$SERVER" ] || say "This runner is already enrolled; keeping its registration"
  elif [ -n "$SERVER" ]; then
    enroll || die "enrollment failed; $EXE is installed, fix the problem and run this again"
    enrolled_now=1
  fi
  case $MODE in
    system | user) install_runner_unit "$TMP/runner-unit" ;;
    launchd) write_unit <"$TMP/runner-unit" ;;
  esac
  install_update_unit
  ci_polkit
  if [ ! -e "$DATA_DIR/config.json" ]; then
    say "Next: in the Dashboard open Runners -> Add runner, then run this again with --server, or:"
    if [ "$MODE" = system ]; then
      say "  sudo -u $NAME $EXE enroll --server https://YOUR-CONTROL-PLANE --data-dir $DATA_DIR"
    else
      say "  ai-runner enroll --server https://YOUR-CONTROL-PLANE --data-dir $DATA_DIR"
    fi
    return
  fi
  if [ "$MODE" = none ]; then
    say "No service manager was set up. Start the runner with: $EXE run --data-dir $DATA_DIR"
  else
    # Nothing to do only when this run changed nothing about a service that is already up: a unit written by an
    # earlier run may never have been started (not enrolled then).
    if [ "$SAME" = 1 ] && [ "$UNIT_CHANGED" = 0 ]; then
      if [ "$enrolled_now$unit_new" = 00 ] && service_active; then
        done_ok "Nothing to do: the runner is already $VERSION"
        return
      fi
      first_start=1
    fi
    if [ "$INSTALLED" = 1 ] && [ "$MODE" != launchd ]; then
      if ! start_service || ! runner_healthy; then rollback_runner; fi
    else
      start_service
    fi
    if [ "$INSTALLED" = 1 ]; then # launchd: no health check, no rollback (README)
      [ "$SAME" = 1 ] || done_ok "Upgraded the runner ${CURRENT:-?} -> ${VERSION#v}; it is running"
      [ "$enrolled_now" = 1 ] || [ "$first_start" = 1 ] || return 0
    fi
  fi
  say "Next: compare the fingerprint with the runner's card in the Dashboard, approve it, then log the AI CLIs in:"
  if [ "$MODE" = system ]; then
    say "  sudo -u $NAME $EXE fingerprint --data-dir $DATA_DIR"
    say "  sudo -u $NAME $EXE cli-login claude --cli-home $CLI_HOME"
  else
    say "  $EXE fingerprint --data-dir $DATA_DIR"
    say "  $EXE cli-login claude"
  fi
}

control_plane_unit() {
  flags="--addr $ADDR --data-dir $DATA_DIR"
  [ -z "$PUBLIC_URL" ] || flags="$flags --public-url $PUBLIC_URL"
  [ -z "$TRUSTED_PROXIES" ] || flags="$flags --trusted-proxies $TRUSTED_PROXIES"
  cat <<EOF
# Kindevai Control Plane, written once by install.sh; later runs keep this file. After a change: systemctl daemon-reload
[Unit]
Description=Kindevai Control Plane
Documentation=$GITHUB/$REPO
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
ExecStart=$EXE serve $flags
UMask=0077
Restart=on-failure
RestartSec=5s
TimeoutStopSec=30s
NoNewPrivileges=yes
EOF
  if [ "$MODE" = system ]; then
    cat <<EOF
User=$NAME
Group=$NAME
PrivateTmp=yes
ProtectSystem=full
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes

[Install]
WantedBy=multi-user.target
EOF
  else
    printf '\n[Install]\nWantedBy=default.target\n'
  fi
}

setup_control_plane() {
  ADDR=${LISTEN:-127.0.0.1:8080}
  if [ "$MODE" = none ]; then
    flags="--addr $ADDR --data-dir $DATA_DIR"
    [ -z "$PUBLIC_URL" ] || flags="$flags --public-url $PUBLIC_URL"
    [ -z "$TRUSTED_PROXIES" ] || flags="$flags --trusted-proxies $TRUSTED_PROXIES"
    say "No service was set up. Start the Control Plane with: $EXE serve $flags"
  else
    [ "$MODE" != system ] || ensure_user
    control_plane_unit >"$TMP/cp-unit"
    unit_new=0
    [ -e "$UNIT" ] || unit_new=1
    write_unit <"$TMP/cp-unit"
    kept=$(sed -n 's/^ExecStart=.* --addr[ =]\([^ ]*\).*/\1/p' "$UNIT" | head -n 1)
    ADDR=${kept:-$ADDR}
    if [ "$SAME" = 1 ] && [ "$unit_new" = 0 ] && service_active; then
      done_ok "Nothing to do: the Control Plane is already $VERSION"
      return
    fi
    if ! start_service && [ "$REPLACED" = 1 ]; then
      if [ "$MODE" = user ]; then logs='journalctl --user'; else logs='journalctl'; fi
      rollback_control_plane
    fi
    wait_healthy
    if [ "$INSTALLED" = 1 ]; then
      [ "$SAME" = 1 ] || done_ok "Upgraded the Control Plane ${CURRENT:-?} -> ${VERSION#v}; it is healthy"
      # A service set up only now (after --no-service) or one that was down still needs the first-run hints.
      [ "$SAME" = 1 ] || [ "$unit_new" = 1 ] || return 0
    fi
  fi
  case $ADDR in
    127.* | localhost:* | '[::1]:'*) ;;
    *) warn "$ADDR serves plain HTTP to the network. Bind to 127.0.0.1 and put an HTTPS reverse proxy in front." ;;
  esac
  if [ -n "$PUBLIC_URL" ] && [ -z "$TRUSTED_PROXIES" ]; then
    say "Behind a reverse proxy, name it with --trusted-proxies (same host: 127.0.0.1/32,::1/128). Forwarded headers"
    say "are ignored otherwise, and remote runners are refused."
  fi
  [ -z "$CADDY" ] || setup_caddy
  if [ "$MODE" = system ]; then
    say "First run: print the one-time setup token with: sudo -u $NAME $EXE setup-token --data-dir $DATA_DIR"
  else
    say "First run: print the one-time setup token with: $EXE setup-token --data-dir $DATA_DIR"
  fi
  say "Then open ${PUBLIC_URL:-http://$ADDR} and create the Owner account."
}

# Adds the site to a Caddy configuration that imports conf.d, if that changes no existing file; prints it otherwise.
setup_caddy() {
  site=$CADDY_DIR/conf.d/kindevai.caddy
  grep -v '^#' "$TMP/x/deploy/caddy/kindevai.caddy" |
    sed -e "s#kindevai\.example\.com#$CADDY#g" -e "s#127\.0\.0\.1:8080#$LISTEN#g" >"$TMP/site"
  if have caddy && [ -w "$CADDY_DIR/conf.d" ] && [ ! -e "$site" ] && [ ! -L "$site" ] &&
    grep -Eq '^[[:space:]]*import[[:space:]]+("?/etc/caddy/|"?\./)?"?conf\.d/(\*|\*\.caddy)"?[[:space:]]*$' "$CADDY_DIR/Caddyfile" 2>/dev/null; then
    (set -C && cat "$TMP/site" >"$site") # set -C: never over a file that appeared meanwhile
    if caddy validate --adapter caddyfile --config "$CADDY_DIR/Caddyfile" >/dev/null 2>&1; then
      chmod 0644 "$site"
      say "Wrote $site. Activate it with: sudo systemctl reload caddy"
      return
    fi
    rm -f "$site"
    warn "Caddy rejects its configuration with this site added, so nothing was changed there"
  fi
  say "Add this site to your Caddy configuration (nothing was written there), then: sudo systemctl reload caddy"
  cat "$TMP/site"
}

cp_healthy() {
  case $ADDR in 0.0.0.0:* | '[::]:'* | :*) at=127.0.0.1:${ADDR##*:} ;; *) at=$ADDR ;; esac
  i=0
  until "$EXE" health --url "http://$at/api/health" >/dev/null 2>&1; do
    i=$((i + 1))
    [ "$i" -lt 30 ] || return 1
    sleep 1
  done
}

wait_healthy() {
  if [ "$MODE" = user ]; then logs='journalctl --user'; else logs='journalctl'; fi
  if ! cp_healthy; then
    [ "$REPLACED" = 1 ] || die "the Control Plane did not become healthy; see: $logs -u $NAME"
    rollback_control_plane
  fi
  say "The Control Plane is running on http://$at"
}

# The new release did not become healthy: the previous binary comes back. A database the new release already
# migrated is refused by the previous one; that needs the pre-migration backup, which only the operator restores.
rollback_control_plane() {
  warn "the new Control Plane did not become healthy; rolling back to ${CURRENT:-the previous binary}"
  mv -f "$EXE.prev" "$EXE"
  start_service
  if cp_healthy; then
    die "the upgrade to $VERSION failed and was rolled back to ${CURRENT:-the previous version}, which is running; see: $logs -u $NAME"
  fi
  b='' # names are pre-migration-<UTC time>-v<from>-to-v<to>.db: the glob sorts them by time
  for f in "$DATA_DIR"/backups/pre-migration-*.db; do
    if [ -f "$f" ]; then b=${f##*/}; fi
  done
  [ -n "$b" ] || die "the upgrade to $VERSION failed and was rolled back, but the previous Control Plane does not start either; see: $logs -u $NAME"
  die "the upgrade to $VERSION failed and was rolled back, but the previous Control Plane does not start either. If its log says \"database schema is newer\", the new release migrated the database: restore the backup taken before that. Stop $NAME, copy $DATA_DIR/backups/$b over $DATA_DIR/db/platform.db, delete $DATA_DIR/db/platform.db-wal and platform.db-shm, start $NAME (README: Automatic backup before migrations)"
}

# What this run does: a new install, or current -> target of an existing one.
plan() {
  detect_installed
  if [ "$UPGRADE" = 1 ] && [ "$INSTALLED" = 0 ]; then
    die "nothing to upgrade: no $BIN at $EXE (and no service file); install it first (without --upgrade), or pass --bin-dir/--data-dir"
  fi
  resolve_version
  if [ "$INSTALLED" = 0 ]; then
    step "Installing Kindevai $COMPONENT ${VERSION#v}"
    return
  fi
  step "Upgrading Kindevai $COMPONENT: ${CURRENT:-unknown} -> ${VERSION#v}"
  if [ "$CURRENT" = "${VERSION#v}" ]; then
    SAME=1
    say "The installed $BIN is already ${VERSION#v}"
  fi
  if [ "$COMPONENT" = control-plane ] && [ "$SAME" = 0 ]; then
    say "The Control Plane backs its database up to $DATA_DIR/backups before it applies migrations"
  fi
}

# Before an upgrade on a terminal, unless --yes: the operator confirms (no terminal: no question).
confirm() {
  [ "$INSTALLED" = 1 ] && [ "$SAME" = 0 ] && [ "$ASSUME_YES" = 0 ] && [ -t 1 ] || return 0
  (: <"$TTY") 2>/dev/null || return 0
  printf 'Upgrade %s to %s? [y/N] ' "$COMPONENT" "${VERSION#v}"
  read -r answer <"$TTY" || answer=''
  case $answer in y | Y | yes | YES) ;; *) die "cancelled; nothing was changed" ;; esac
}

dry_run() {
  if [ "$COMPONENT" = runner ]; then
    case $MODE in system | user) runner_template && install_runner_unit "$TMP/runner-unit" && install_update_unit ;; esac
  fi
  if [ "$SAME" = 1 ]; then say "Would change no binary"; else say "Would install $EXE ${VERSION#v} (the previous one kept as $EXE.prev)"; fi
  [ "$MODE" = none ] || [ "$INSTALLED" = 0 ] || say "Would restart $NAME and check its health, rolling back on failure"
  done_ok "Dry run: nothing was changed"
}

main() {
  parse_args "$@"
  for c in curl tar awk; do have "$c" || die "$c is required"; done
  detect_platform
  set_paths
  check_ci_workloads
  check_server
  plan
  TMP=$(mktemp -d)
  trap 'rm -rf "$TMP"' EXIT
  trap 'exit 130' INT TERM
  download
  if [ "$DRY_RUN" = 1 ]; then
    dry_run
    return
  fi
  confirm
  install_binary
  case $COMPONENT in
    runner) setup_runner ;;
    control-plane) setup_control_plane ;;
  esac
}

main "$@"
