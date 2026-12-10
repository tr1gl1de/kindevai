#!/bin/sh
# Kindevai installer: downloads a release binary, verifies it and sets up a service. Linux/WSL2 and macOS.
#   curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane
#   curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --server https://kindevai.example.com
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
SERVER='' TOKEN_FILE=''
LISTEN='' PUBLIC_URL='' TRUSTED_PROXIES='' CADDY=''
TMP=''

say() { printf '%s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() {
  printf 'error: %s\n' "$*" >&2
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
Run the same command again to upgrade. An existing service file is never overwritten.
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

  # How the service runs: system (root), user (systemd --user), launchd (macOS runner) or none.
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
  CLI_HOME=''
  if [ "$MODE" = system ] && [ "$COMPONENT" = runner ]; then CLI_HOME=$STATE_DIR/$NAME-home; fi
  [ "$MODE" != launchd ] || safe "your home directory ($HOME)" "$HOME"
  if [ -n "$UNIT" ] && [ -e "$UNIT" ] && [ -n "$LISTEN$PUBLIC_URL$TRUSTED_PROXIES" ]; then
    die "$UNIT already exists and is not overwritten: change the flags on its ExecStart line yourself, or remove it and run this again"
  fi
}

fetch() { curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 -o "$2" "$1"; }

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

# The checksums come from the same place as the archive, so provenance is the stronger check: when the GitHub CLI can
# verify it, a failure is fatal.
verify_attestation() {
  if have gh && gh auth status >/dev/null 2>&1; then
    gh attestation verify "$1" --repo "$REPO" --signer-workflow "$REPO/.github/workflows/release.yml" >/dev/null ||
      die "the build provenance could not be verified; refusing to install it"
    say "Checksum and build provenance verified"
  elif [ "$REQUIRE_ATTESTATION" = 1 ]; then
    die "--verify-attestation needs the GitHub CLI, logged in (gh auth login)"
  else
    say "Checksum verified (build provenance was not checked: that needs the GitHub CLI, logged in)"
  fi
}

install_binary() {
  mkdir -p "$BIN_DIR" 2>/dev/null || true
  [ -w "$BIN_DIR" ] || die "cannot write to $BIN_DIR; choose another --bin-dir"
  cp "$TMP/x/$BIN" "$EXE.new"
  chmod 0755 "$EXE.new"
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
# governor run on the node), and TimeoutStopSec leaves the agent's 60 s runner stop (the variable) plus 30 s. An
# existing unit is kept: its agent stops the runners within 25 s, inside the old TimeoutStopSec=30s.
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

# KIN-213: the system runner user manages the CI runners' systemd slices (kindevai-ghr*.slice: limits, start, stop)
# without root. The rule allows only those verbs on those units, for that user; nothing else changes.
ci_polkit() {
  [ "$CI_WORKLOADS" = 1 ] && [ "$MODE" = system ] || return 0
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

runner_unit() {
  u=$TMP/x/deploy/runner
  case $MODE in
    system) sed -e "s#/usr/local/bin/ai-runner run --data-dir /var/lib/kindevai-runner#$EXE run --data-dir $DATA_DIR#" "$u/kindevai-runner.service" |
      sed -e "s#^Environment=KINDEV_RUNNER_CLI_HOME=.*#Environment=KINDEV_RUNNER_CLI_HOME=$CLI_HOME#" ;;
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

setup_runner() {
  check_runner_prerequisites
  [ "$MODE" != system ] || ensure_user
  if [ -e "$DATA_DIR/config.json" ]; then
    [ -z "$SERVER" ] || say "This runner is already enrolled; keeping its registration"
  elif [ -n "$SERVER" ]; then
    enroll || die "enrollment failed; $EXE is installed, fix the problem and run this again"
  fi
  if [ "$CI_WORKLOADS" = 1 ]; then
    [ "$OS" = linux ] || die "--ci-workloads needs Linux"
    have docker || die "--ci-workloads needs Docker; install it first (e.g. sudo apt-get install docker.io)"
    if [ "$MODE" = system ] && ! grep -q '^docker:' "$GROUP_FILE"; then die "--ci-workloads: there is no docker group"; fi
    if [ -n "$UNIT" ] && [ -e "$UNIT" ] && ! grep -q -- '--ci-workloads' "$UNIT"; then
      warn "the existing $UNIT is kept as it is, without --ci-workloads; add the flag to its ExecStart by hand"
    fi
  fi
  [ "$MODE" = none ] || { runner_unit | ci_unit >"$TMP/runner-unit" && write_unit <"$TMP/runner-unit"; }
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
    start_service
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
    write_unit <"$TMP/cp-unit"
    kept=$(sed -n 's/^ExecStart=.* --addr[ =]\([^ ]*\).*/\1/p' "$UNIT" | head -n 1)
    ADDR=${kept:-$ADDR}
    start_service
    wait_healthy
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

wait_healthy() {
  case $ADDR in 0.0.0.0:* | '[::]:'* | :*) at=127.0.0.1:${ADDR##*:} ;; *) at=$ADDR ;; esac
  i=0
  until "$EXE" health --url "http://$at/api/health" >/dev/null 2>&1; do
    i=$((i + 1))
    if [ "$i" -ge 30 ]; then
      if [ "$MODE" = user ]; then logs='journalctl --user'; else logs='journalctl'; fi
      die "the Control Plane did not become healthy; see: $logs -u $NAME"
    fi
    sleep 1
  done
  say "The Control Plane is running on http://$at"
}

main() {
  parse_args "$@"
  for c in curl tar awk; do have "$c" || die "$c is required"; done
  detect_platform
  set_paths
  resolve_version
  TMP=$(mktemp -d)
  trap 'rm -rf "$TMP"' EXIT
  trap 'exit 130' INT TERM
  download
  install_binary
  case $COMPONENT in
    runner) setup_runner ;;
    control-plane) setup_control_plane ;;
  esac
}

main "$@"
