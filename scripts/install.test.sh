#!/usr/bin/env bash
# Tests for install.sh (KIN-128): fake curl/uname/id/systemctl/launchctl/gh on PATH, a fake release on disk and a
# throwaway HOME. No network, no root, no real service manager. Run: make test-scripts
set -u
here=$(cd "$(dirname "$0")" && pwd)
script="$here/../install.sh"
tmp=$(mktemp -d) || exit 1
[ -n "$tmp" ] && [ -d "$tmp" ] || exit 1 # never run the cases below against real paths
trap 'rm -rf "$tmp"' EXIT
fail=0
bad() { echo "FAIL: $1"; sed 's/^/    /' "$tmp/out"; fail=1; }
: >"$tmp/out"

sha() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }

# ---- fake releases for every platform: v1.2.3, v1.2.4 (an upgrade), v1.2.5 (a binary that does not run) ----
release() { # release <version> [broken]
  rel="$tmp/www/v$1"; mkdir -p "$rel"
  for b in ai-platform ai-runner; do
    d="$tmp/pack-$b-$1"; mkdir -p "$d/deploy"; cp -r "$here/../deploy/runner" "$here/../deploy/caddy" "$d/deploy/"
    cat >"$d/$b" <<FAKE
#!/bin/sh
echo "\${0##*/} \$*" >>"\$FAKE_LOG"
case \$1 in
  enroll)
    [ -z "\${FAKE_ENROLL_FAIL:-}" ] || exit 1
    while [ \$# -gt 0 ]; do [ "\$1" = --data-dir ] && mkdir -p "\$2" && echo {} >"\$2/config.json"; shift; done ;;
  version) [ -z "${2:-}" ] || exit 1; [ "$b" = ai-runner ] && echo "ai-runner $1 linux/amd64" || echo "$1" ;;
  health) [ "\${FAKE_UNHEALTHY:-}" != "$1" ] && [ "\${FAKE_UNHEALTHY:-}" != all ] || exit 1 ;;
esac
exit 0
FAKE
    chmod +x "$d/$b"
    n=kindevai; [ "$b" = ai-runner ] && n=kindevai-runner
    for p in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do
      tar -C "$d" -czf "$rel/${n}_$1_$p.tar.gz" "$b" deploy
    done
  done
  (cd "$rel" && for f in *.tar.gz; do echo "$(sha "$f")  $f"; done >SHA256SUMS)
}
release 1.2.3; release 1.2.4; release 1.2.5 broken
rel="$tmp/www/v1.2.3"

# ---- fakes ----
mkdir -p "$tmp/bin"
mk() { cat >"$tmp/bin/$1"; chmod +x "$tmp/bin/$1"; }
mk curl <<'FAKE'
#!/bin/sh
out= url= args=" $* "
while [ $# -gt 0 ]; do case $1 in
  -o) out=$2; shift 2 ;; -w | --max-time | --noproxy | --proto | --proto-redir | --retry) shift 2 ;; -*) shift ;; *) url=$1; shift ;;
esac; done
echo "curl $url" >>"$FAKE_LOG"
case $url in
  https://github.com/tr1gl1de/kindevai/releases/latest)
    [ -z "${FAKE_OFFLINE:-}" ] || exit 6
    printf %s "${FAKE_LATEST-https://github.com/tr1gl1de/kindevai/releases/tag/v1.2.3}" ;;
  https://github.com/tr1gl1de/kindevai/releases/download/*)
    f=$FAKE_WWW/${url#*/releases/download/}
    [ -f "$f" ] || exit 22
    cp "$f" "$out" ;;
  */api/health)
    case $args in *" --noproxy * "*) ;; *) echo "curl: (5) the proxy was asked" >&2; exit 5 ;; esac # ai-runner never uses one
    [ -z "${FAKE_SERVER_DOWN:-}" ] || { echo "curl: (7) Failed to connect" >&2; exit 7; } ;;
  *) exit 22 ;;
esac
FAKE
mk uname <<'FAKE'
#!/bin/sh
case ${1:-} in -s) echo "${FAKE_OS:-Linux}" ;; -m) echo "${FAKE_ARCH:-x86_64}" ;; -r) echo "${FAKE_KERNEL:-6.8.0-31}" ;; esac
FAKE
mk id <<'FAKE'
#!/bin/sh
[ "$*" = -u ] && echo "${FAKE_UID:-1000}" && exit 0
exit 1 # id <service user>: does not exist yet
FAKE
mk systemctl <<'FAKE'
#!/bin/sh
echo "systemctl $*" >>"$FAKE_LOG"
[ -z "${FAKE_NO_SYSTEMD:-}" ] || exit 1
case "$*" in
  *is-active*)
    [ -z "${FAKE_INACTIVE:-}" ] || exit 3
    [ -z "${FAKE_INACTIVE_UNTIL_RESTART:-}" ] || grep -q "^systemctl .*restart" "$FAKE_LOG" || exit 3 ;;
  *show*NRestarts*) echo "${FAKE_NRESTARTS:-0}" ;;
esac
FAKE
mk launchctl <<'FAKE'
#!/bin/sh
echo "launchctl $*" >>"$FAKE_LOG"
[ "$1" != print ] || [ -z "${FAKE_INACTIVE:-}" ] || exit 113
[ "$1" != bootstrap ] || [ "$(grep -c "launchctl bootstrap" "$FAKE_LOG")" -gt "${FAKE_BOOTSTRAP_FAILS:-0}" ]
FAKE
mk caddy <<'FAKE'
#!/bin/sh
echo "caddy $*" >>"$FAKE_LOG"
[ -z "${FAKE_CADDY_INVALID:-}" ]
FAKE
mk pkaction <<'FAKE'
#!/bin/sh
[ "${FAKE_POLKIT:-}" != broken ] || exit 1
echo "pkaction version ${FAKE_POLKIT:-124}"
FAKE
for c in useradd chown; do
  mk "$c" <<'FAKE'
#!/bin/sh
echo "${0##*/} $*" >>"$FAKE_LOG"
FAKE
done
mk runuser <<'FAKE'
#!/bin/sh
echo "runuser $*" >>"$FAKE_LOG"
while [ "$1" != -- ]; do shift; done
shift
[ "$1 $2" != "env -i" ] || shift 2 # keep FAKE_LOG
exec env "$@"
FAKE
for c in git nft claude codex sleep; do echo '#!/bin/sh' | mk "$c"; done
gh_fake() { # gh_fake <auth exit> <ok|old|noflag|tampered|missing|offline|refused|api>: what `gh attestation verify` does
  mk gh <<FAKE
#!/bin/sh
echo "gh \$*" >>"\$FAKE_LOG"
mode=$2
[ "\$1" != auth ] || exit $1
[ "\$1" = attestation ] || exit 1
if [ "\$mode" = old ]; then # gh 2.45.0 of Ubuntu, also for --help
  printf 'unknown command "attestation" for "gh"\n\nUsage:  gh <command> <subcommand> [flags]\n\nAvailable commands:\n  alias\n' >&2; exit 1
fi
case "\$*" in
  *--help*) echo "  --repo string"; [ "\$mode" = noflag ] || echo "  --signer-workflow string"; exit 0 ;;
esac
case \$mode in
  ok) exit 0 ;;
  tampered) echo 'Error: verifying with issuer "sigstore.dev"' >&2 ;;
  missing) printf '\n%s\n' 'Error: HTTP 404: Not Found (https://api.github.com/repos/tr1gl1de/kindevai/attestations/sha256:0?per_page=30)' >&2 ;;
  offline) printf 'error connecting to api.github.com\ncheck your internet connection or https://githubstatus.com\n' >&2 ;;
  refused) printf '\n%s\n' 'Error: Get "https://api.github.com/repos/tr1gl1de/kindevai/attestations/sha256:0": proxyconnect tcp: dial tcp 127.0.0.1:1: connect: connection refused' >&2 ;;
  api) printf '\n%s\n' 'Error: HTTP 403: API rate limit exceeded (https://api.github.com/repos/tr1gl1de/kindevai/attestations/sha256:0)' >&2 ;;
esac
exit 1
FAKE
}
export PATH="$tmp/bin:$PATH"

n=0
run() { # run <args...>: output in $tmp/out, exit code in $rc, calls in $FAKE_LOG
  rc=0; sh "$script" "$@" >"$tmp/out" 2>&1 </dev/null || rc=$?
}
fresh() {
  n=$((n + 1)); export HOME="$tmp/home$n"; mkdir -p "$HOME"
  export FAKE_LOG="$tmp/log$n" FAKE_WWW="$tmp/www"; : >"$FAKE_LOG"
  export KINDEV_INSTALL_PROC="$tmp/proc$n" KINDEV_INSTALL_UNIT_DIR="$tmp/units$n" KINDEV_INSTALL_STATE_DIR="$tmp/state$n"
  export KINDEV_INSTALL_CADDY_DIR="$tmp/caddy$n"; mkdir -p "$KINDEV_INSTALL_CADDY_DIR"
  export KINDEV_INSTALL_TTY="$tmp/no-tty" KINDEV_INSTALL_POLKIT_DIR="$tmp/polkit$n"
  mkdir -p "$KINDEV_INSTALL_PROC/sys/kernel" "$KINDEV_INSTALL_PROC/sys/user" "$KINDEV_INSTALL_UNIT_DIR"
  echo Linux >"$KINDEV_INSTALL_PROC/version"
  unset KINDEV_INSTALL_GROUP_FILE XDG_DATA_HOME XDG_CONFIG_HOME FAKE_OS FAKE_ARCH FAKE_UID FAKE_LATEST FAKE_OFFLINE FAKE_KERNEL FAKE_NO_SYSTEMD FAKE_ENROLL_FAIL FAKE_BOOTSTRAP_FAILS FAKE_CADDY_INVALID FAKE_INACTIVE FAKE_NRESTARTS FAKE_UNHEALTHY FAKE_SERVER_DOWN FAKE_INACTIVE_UNTIL_RESTART FAKE_POLKIT NO_COLOR
  umask 077
  gh_fake 1 ok # not logged in, whatever the machine running the tests has
}
ok() { [ "$rc" -eq 0 ] || bad "$1: exit $rc"; }
fails() { [ "$rc" -ne 0 ] || bad "$1: expected a failure"; }
says() { grep -q -- "$2" "$tmp/out" || bad "$1: no '$2' in the output"; }
quiet() { ! grep -q -- "$2" "$tmp/out" || bad "$1: unexpected '$2'"; }
called() { grep -q -- "$2" "$FAKE_LOG" || { cp "$FAKE_LOG" "$tmp/out"; bad "$1: not called: $2"; }; }
notcalled() { ! grep -q -- "$2" "$FAKE_LOG" || { cp "$FAKE_LOG" "$tmp/out"; bad "$1: called: $2"; }; }
has() { grep -q -- "$3" "$2" 2>/dev/null || { cp "$2" "$tmp/out" 2>/dev/null; bad "$1: no '$3' in $2"; }; }
user_unit() { echo "$HOME/.config/systemd/user/$1.service"; }
cp_ready() { [ -e "$HOME/.local/bin/ai-platform" ]; }

# ---- arguments ----
fresh; run; fails "no component"; says "no component" "usage"
fresh; run --help; ok help; says help control-plane
fresh; run runner --token s3cret; fails "--token"; says "--token" "token-file"; quiet "token not echoed" s3cret
fresh; run runner --token=s3cret; fails "--token="; quiet "token= not echoed" s3cret
fresh; run runner --bogus; fails "unknown option"
fresh; run runner --version; fails "option without a value"
fresh; run control-plane --public-url 'https://x"; rm -rf /'; fails "unsafe public url"
fresh; run control-plane --listen "127.0.0.1:80
User=root"; fails "unit injection by newline"
fresh; run control-plane --public-url ftp://x; fails "public url scheme"
fresh; run control-plane --version '../../evil'; fails "version traversal"
fresh; run runner --server cp.example; fails "server without scheme"
fresh; run control-plane --server https://x; fails "runner option on the control plane"

# ---- release lookup, platform, integrity ----
fresh; export FAKE_LATEST=https://github.com/tr1gl1de/kindevai/releases; run control-plane
fails "no release"; says "no release" "no Kindevai release"; [ ! -e "$HOME/.local" ] || bad "no release: touched HOME"
fresh; export FAKE_OFFLINE=1; run control-plane; fails offline; says offline "cannot reach"
fresh; run control-plane --version v9.9.9; fails "missing version"; says "missing version" "v9.9.9"
fresh; export FAKE_OS=FreeBSD; run runner; fails "unsupported os"; says "unsupported os" FreeBSD
fresh; export FAKE_ARCH=riscv64; run runner; fails "unsupported arch"; says "unsupported arch" riscv64
for a in x86_64:amd64 amd64:amd64 aarch64:arm64 arm64:arm64; do
  for o in Linux:linux Darwin:darwin; do
    fresh; export FAKE_OS=${o%:*} FAKE_ARCH=${a%:*}; run runner --no-service
    ok "$o $a"; called "$o $a" "kindevai-runner_1.2.3_${o#*:}_${a#*:}.tar.gz"
  done
done
fresh; run control-plane --version 1.2.3 --no-service; ok "version without v"; notcalled "explicit version" releases/latest
w="$tmp/www/v6.6.6"; mkdir -p "$w"; cp "$rel/kindevai_1.2.3_linux_amd64.tar.gz" "$w/kindevai_6.6.6_linux_amd64.tar.gz"
echo "$(sha "$0")  kindevai_6.6.6_linux_amd64.tar.gz" >"$w/SHA256SUMS"
fresh; run control-plane --version v6.6.6; fails "bad checksum"; says "bad checksum" "checksum mismatch"
! cp_ready || bad "bad checksum: installed anyway"
: >"$w/SHA256SUMS"
fresh; run control-plane --version v6.6.6; fails "archive not listed in SHA256SUMS"
fresh; gh_fake 0 ok; run control-plane --no-service; ok attested; says attested "build provenance verified"
called attested "gh attestation verify .* --repo tr1gl1de/kindevai"
called "signed by the release workflow" "--signer-workflow tr1gl1de/kindevai/.github/workflows/release.yml"
fresh; gh_fake 0 ok; run control-plane --no-service --verify-attestation; ok "required attestation"
fresh; gh_fake 1 ok; run control-plane --no-service; ok "gh logged out"; says "gh logged out" "provenance was not checked"
fresh; gh_fake 1 ok; run control-plane --no-service --verify-attestation; fails "required attestation, gh logged out"
says "required attestation, gh logged out" "gh auth login"
# KIN-264: a gh without `attestation verify --signer-workflow` cannot check anything: like no gh, not a failed check.
for m in old noflag; do for auth in 0 1; do
  fresh; gh_fake $auth $m; run control-plane --no-service; ok "$m gh, auth $auth"; cp_ready || bad "$m gh: not installed"
  says "$m gh" "provenance was not checked.*too old.*https://cli.github.com"; quiet "$m gh: usage text" "Usage:\|unknown command"
  fresh; gh_fake $auth $m; run control-plane --no-service --verify-attestation; fails "$m gh, required"; ! cp_ready || bad "$m gh, required: installed"
  says "$m gh, required" "--verify-attestation.*too old.*https://cli.github.com"; quiet "$m gh, required: usage text" "Usage:\|unknown command"
done; done
for flag in '' --verify-attestation; do
  for m in tampered missing; do
    fresh; gh_fake 0 $m; run control-plane --no-service $flag; fails "$m $flag"; ! cp_ready || bad "$m $flag: installed"
    says "$m $flag" "provenance could not be verified; refusing"
  done
  for m in offline refused api; do
    fresh; gh_fake 0 $m; run control-plane --no-service $flag; fails "$m $flag"; ! cp_ready || bad "$m $flag: installed"
    says "$m $flag" "GitHub could not be asked"; says "$m $flag: what to do" "run this again"; quiet "$m $flag" "could not be verified"
  done
done

mkdir -p "$tmp/evil" "$tmp/www/v5.5.5"; ln -s /etc/passwd "$tmp/evil/ai-platform"
tar -C "$tmp/evil" -czf "$tmp/www/v5.5.5/kindevai_5.5.5_linux_amd64.tar.gz" ai-platform
echo "$(sha "$tmp/www/v5.5.5/kindevai_5.5.5_linux_amd64.tar.gz")  kindevai_5.5.5_linux_amd64.tar.gz" >"$tmp/www/v5.5.5/SHA256SUMS"
fresh; run control-plane --version v5.5.5; fails "a symlink instead of the binary"; ! cp_ready || bad "a symlink was installed"

# ---- binary location ----
fresh; run control-plane --no-service; ok "user install"; [ -x "$HOME/.local/bin/ai-platform" ] || bad "user bin dir"
says "PATH hint" PATH; notcalled "--no-service" systemctl
fresh; run control-plane --no-service --bin-dir "$HOME/opt"; ok "--bin-dir"; [ -x "$HOME/opt/ai-platform" ] || bad "--bin-dir"

# ---- runner ----
fresh; run runner; ok "runner without --server"; says "enroll hint" "ai-runner enroll --server"
notcalled "not enrolled: not started" enable
fresh; : >"$HOME/tok"; run runner --server https://cp.example --token-file "$HOME/tok"; ok enroll
called enroll "ai-runner enroll --server https://cp.example --data-dir $HOME/.local/share/kindevai-runner --token-file $HOME/tok"
called "runner enabled" "systemctl --user enable kindevai-runner"; called "runner restarted" "systemctl --user restart kindevai-runner"
has "user unit" "$(user_unit kindevai-runner)" "ExecStart=$HOME/.local/bin/ai-runner run --data-dir $HOME/.local/share/kindevai-runner"
echo "# mine" >>"$(user_unit kindevai-runner)"; run runner; ok upgrade
has "upgrade keeps the user's unit" "$(user_unit kindevai-runner)" "# mine"
[ "$(grep -c "ai-runner enroll" "$FAKE_LOG")" = 1 ] || bad "upgrade enrolled again"
run runner --server https://cp.example; ok "already enrolled"; says "already enrolled" "already enrolled"
fresh; run runner --server https://cp.example; fails "no terminal, no token file"; says "no terminal" token-file
fresh; run runner --server https://cp.example --token-file "$HOME/none"; fails "unreadable token file"
# KIN-264: an unreachable Control Plane is reported before the download and before the token is asked for.
for u in https://cp.example http://127.0.0.1:8080/ http://LocalHost:8080 'http://[::1]:8080' https://127.evil.example; do
  fresh; export FAKE_SERVER_DOWN=1; run runner --server "$u"; fails "$u down"
  says "$u down" "cannot reach the Control Plane at $(printf %s "$u" | sed 's/[][]/\\&/g')"; says "$u down: cause" "Failed to connect"
  grep -qxF "curl ${u%/}/api/health" "$FAKE_LOG" || bad "$u: health not asked"; notcalled "$u down: no download" releases; notcalled "$u down: no enrollment" enroll
  case $u in http:*) says "$u loopback" "this very machine.*public URL" ;; *) quiet "$u loopback" "this very machine" ;; esac
done
fresh; : >"$HOME/tok"; run runner --server https://cp.example --token-file "$HOME/tok"; export FAKE_SERVER_DOWN=1
run runner --server https://cp.example; ok "an enrolled runner upgrades while the Control Plane is down"
fresh; : >"$HOME/tok"; export FAKE_ENROLL_FAIL=1; run runner --server https://cp.example --token-file "$HOME/tok"
fails "enroll failure"; notcalled "enroll failure: no service" enable
fresh; : >"$HOME/tok"; export FAKE_NO_SYSTEMD=1; run runner --server https://cp.example --token-file "$HOME/tok"
ok "no systemd"; says "no systemd" "ai-runner run"
fresh; : >"$HOME/tok"; export FAKE_OS=Darwin; run runner --server https://cp.example --token-file "$HOME/tok"; ok macos
plist="$HOME/Library/LaunchAgents/io.kindevai.runner.plist"
has plist "$plist" "<string>$HOME/.local/bin/ai-runner</string>"; has "plist data" "$plist" "<string>$HOME/.local/share/kindevai-runner</string>"
called launchd "launchctl bootstrap gui/1000"; ! grep -q YOUR_USER "$plist" || bad "plist placeholder"
fresh; : >"$HOME/tok"; export FAKE_UID=0; run runner --server https://cp.example --token-file "$HOME/tok" --bin-dir "$HOME/b"; ok "system runner"
called "service user" "useradd --system"; called "enrolled as the service user" "runuser -u kindevai-runner -- .*enroll"
has "system unit" "$KINDEV_INSTALL_UNIT_DIR/kindevai-runner.service" "ExecStart=$HOME/b/ai-runner run"
notcalled "a root-owned token file is piped, not passed" "token-file"
# The CLI logins live in the service user's home, which must not be inside the data directory (ai-runner refuses that).
has "system CLI home" "$KINDEV_INSTALL_UNIT_DIR/kindevai-runner.service" "^Environment=KINDEV_RUNNER_CLI_HOME=$KINDEV_INSTALL_STATE_DIR/kindevai-runner-home\$"
called "service user's home" "useradd .*--home-dir $KINDEV_INSTALL_STATE_DIR/kindevai-runner-home"
says "system login hint" "sudo -u kindevai-runner .*ai-runner cli-login claude --cli-home $KINDEV_INSTALL_STATE_DIR/kindevai-runner-home"
says "system fingerprint hint" "sudo -u kindevai-runner .*ai-runner fingerprint"
called "clean environment for the service user" "runuser -u kindevai-runner -- env -i HOME=$KINDEV_INSTALL_STATE_DIR/kindevai-runner-home"
fresh; : >"$HOME/tok"; chmod 0644 "$HOME/tok"; export FAKE_UID=0; run runner --server https://cp.example --token-file "$HOME/tok" --bin-dir "$HOME/b"
fails "a world-readable token file as root"; notcalled "world-readable token" enroll
# Root never takes over a directory that is in use.
fresh; export FAKE_UID=0; mkdir -p "$HOME/work"; echo x >"$HOME/work/file"; run runner --data-dir "$HOME/work" --bin-dir "$HOME/b"
fails "a data directory in use"; notcalled "a data directory in use" chown
fresh; export FAKE_UID=0; mkdir -p "$HOME/real"; ln -s "$HOME/real" "$HOME/link"; run control-plane --data-dir "$HOME/link" --bin-dir "$HOME/b"
fails "a symlinked data directory"; notcalled "a symlinked data directory" chown
fresh; export FAKE_UID=0 FAKE_NO_SYSTEMD=1; : >"$HOME/tok"; run runner --server https://cp.example --token-file "$HOME/tok" --bin-dir "$HOME/b"
ok "root without systemd"; says "root without systemd" "ai-runner run --data-dir"; notcalled "root without systemd" useradd
# launchd: bootout is asynchronous, so the first bootstrap attempts may fail
fresh; : >"$HOME/tok"; export FAKE_OS=Darwin FAKE_BOOTSTRAP_FAILS=2; run runner --server https://cp.example --token-file "$HOME/tok"; ok "launchd retries"
fresh; : >"$HOME/tok"; export FAKE_OS=Darwin FAKE_BOOTSTRAP_FAILS=99; run runner --server https://cp.example --token-file "$HOME/tok"; fails "launchd never starts"
fresh; export FAKE_OS=Darwin; HOME="$tmp/ho#me"; mkdir -p "$HOME"; run runner --bin-dir "$tmp/b" --data-dir "$tmp/d"; fails "a home the plist cannot take"
fresh; export FAKE_OS=Darwin FAKE_UID=0; run runner; fails "macOS runner as root"

# ---- --ci-workloads (KIN-210: SSH provisioning installs the runner with Docker workloads) ----
mk docker <<'FAKE'
#!/bin/sh
echo "docker $*" >>"$FAKE_LOG"
FAKE
fresh; export FAKE_UID=0 KINDEV_INSTALL_GROUP_FILE="$tmp/group$n"; echo "docker:x:998:" >"$KINDEV_INSTALL_GROUP_FILE"; : >"$HOME/tok"
run runner --ci-workloads --server https://cp.example --token-file "$HOME/tok" --bin-dir "$HOME/b"; ok "ci workloads"
u="$KINDEV_INSTALL_UNIT_DIR/kindevai-runner.service"
has "ci flag" "$u" "^ExecStart=$HOME/b/ai-runner run --data-dir .* --ci-workloads\$"
has "docker group" "$u" "^SupplementaryGroups=docker\$"; has "after docker" "$u" "^After=network-online.target docker.service\$"
has "restart always" "$u" "^Restart=always\$"; has "stop timeout" "$u" "^TimeoutStopSec=90s\$" # KIN-216
has "shutdown grace" "$u" "^Environment=KINDEV_RUNNER_SHUTDOWN_GRACE=60s\$"
p="$KINDEV_INSTALL_POLKIT_DIR/50-kindevai-runner-slices.rules"
has "polkit user" "$p" 'subject.user === "kindevai-runner"'; has "polkit slices only" "$p" 'kindevai-ghr(-\[a-z0-9\]{1,32})?\\\.slice\$/'
has "polkit verbs" "$p" 'verb === "set-property" || verb === "start" || verb === "stop"'
# Re-provisioning (user service here: the fake system user cannot own directories) neither enrolls nor writes twice.
fresh; : >"$HOME/tok"; u=$(user_unit kindevai-runner)
run runner --ci-workloads --server https://cp.example --token-file "$HOME/tok"; ok "ci workloads (user)"
run runner --ci-workloads --server https://cp.example --token-file "$HOME/tok"; ok "ci workloads again"
[ "$(grep -c "ai-runner enroll" "$FAKE_LOG")" = 1 ] || bad "re-provisioning enrolled again"
[ "$(grep -c -- "--ci-workloads" "$u")" = 1 ] || bad "re-provisioning changed the unit"
[ "$(find "$(dirname "$u")" -type f ! -name kindevai-runner-update.service | wc -l)" -eq 1 ] || bad "re-provisioning wrote a second unit"
fresh; export FAKE_UID=0 KINDEV_INSTALL_GROUP_FILE="$tmp/group$n"; : >"$KINDEV_INSTALL_GROUP_FILE"; run runner --ci-workloads --bin-dir "$HOME/b"
fails "ci workloads without a docker group"
fresh; run runner --ci-workloads; ok "user ci workloads"; has "user ci flag" "$(user_unit kindevai-runner)" " --ci-workloads\$"
[ ! -e "$KINDEV_INSTALL_POLKIT_DIR" ] || bad "a user service wrote a polkit rule"
fresh; export FAKE_OS=Darwin; run runner --ci-workloads; fails "ci workloads on macOS"
fresh; run control-plane --ci-workloads; fails "ci workloads is a runner option"
# KIN-635: a host that cannot run CI workloads is refused before the download, the binary and the one-time token.
refused_early() { # refused_early <case>
  fails "$1"; notcalled "$1: no download" releases/download; notcalled "$1: the token is not spent" enroll
  [ ! -e "$HOME/.local/bin/ai-runner" ] && [ ! -e "$HOME/b/ai-runner" ] || bad "$1: the binary was installed"
}
fresh; export FAKE_OS=Darwin; : >"$HOME/tok"; run runner --ci-workloads --server https://cp.example --token-file "$HOME/tok"
refused_early "ci workloads on macOS"; says "ci workloads on macOS" "needs Linux"
fresh; export FAKE_UID=0 KINDEV_INSTALL_GROUP_FILE="$tmp/group$n"; : >"$KINDEV_INSTALL_GROUP_FILE"; : >"$HOME/tok"
run runner --ci-workloads --server https://cp.example --token-file "$HOME/tok" --bin-dir "$HOME/b"
refused_early "ci workloads without a docker group, enrolling"; says "no docker group" "no docker group"
# ... also when --ci-workloads comes from the existing unit of an upgrade: nothing is replaced.
fresh; export FAKE_UID=0 KINDEV_INSTALL_GROUP_FILE="$tmp/group$n"; echo "docker:x:998:" >"$KINDEV_INSTALL_GROUP_FILE"
run runner --ci-workloads --bin-dir "$HOME/b"; ok "ci install before docker went away"; : >"$KINDEV_INSTALL_GROUP_FILE"
export FAKE_LATEST=https://github.com/tr1gl1de/kindevai/releases/tag/v1.2.4; run runner --upgrade --bin-dir "$HOME/b"
fails "upgrade of a ci unit without a docker group"; says "inherited ci flag" "no docker group"
[ "$("$HOME/b/ai-runner" version | awk '{ print $2 }')" = 1.2.3 ] || bad "upgrade of a ci unit without docker: binary replaced"

# ---- runner prerequisites (warnings only) ----
fresh; run runner; says "prereq ok" "prerequisites: ok"
fresh; export FAKE_KERNEL=5.10.0-8; run runner; ok kernel; says kernel "5.12"
fresh; export FAKE_KERNEL=5.12.1; run runner; says "kernel 5.12" "prerequisites: ok"
fresh; echo 1 >"$KINDEV_INSTALL_PROC/sys/kernel/apparmor_restrict_unprivileged_userns"; run runner
says apparmor "kernel.apparmor_restrict_unprivileged_userns=0"
fresh; echo 0 >"$KINDEV_INSTALL_PROC/sys/kernel/unprivileged_userns_clone"; run runner; says userns "kernel.unprivileged_userns_clone=1"
fresh; echo 0 >"$KINDEV_INSTALL_PROC/sys/user/max_user_namespaces"; run runner; says maxns "user.max_user_namespaces"
fresh; export FAKE_NO_SYSTEMD=1; echo "Linux microsoft-standard-WSL2" >"$KINDEV_INSTALL_PROC/version"; run runner; says wsl "systemd=true"
fresh; export FAKE_OS=Darwin; run runner; says macos "Linux/WSL2 only"

# ---- control plane ----
fresh; run control-plane; ok cp
has "cp unit" "$(user_unit kindevai)" "ExecStart=$HOME/.local/bin/ai-platform serve --addr 127.0.0.1:8080 --data-dir $HOME/.local/share/kindevai\$"
called "cp started" "systemctl --user restart kindevai"; called "cp health" "ai-platform health --url http://127.0.0.1:8080/api/health"
says "setup token command" "setup-token --data-dir"; notcalled "the setup token is never read" "ai-platform setup-token"
fresh; run control-plane --listen 127.0.0.1:9000 --public-url https://kindev.example.com; ok "behind a proxy"
has "proxy: url" "$(user_unit kindevai)" "--public-url https://kindev.example.com"
! grep -q trusted-proxies "$(user_unit kindevai)" || bad "no proxy is trusted unless asked for"
says "trust hint" "--trusted-proxies"
run control-plane; ok "cp upgrade"; has "upgrade keeps the settings" "$(user_unit kindevai)" "--addr 127.0.0.1:9000"
called "upgrade health uses the kept port" "health --url http://127.0.0.1:9000/api/health"
run control-plane --listen 127.0.0.1:9001; fails "existing unit is not overwritten"; says "existing unit" "already exists"
has "unit untouched" "$(user_unit kindevai)" "--addr 127.0.0.1:9000"
fresh; run control-plane --listen 0.0.0.0:8080; ok public; says "public bind" "plain HTTP"
called "wildcard health" "health --url http://127.0.0.1:8080/api/health"
fresh; run control-plane --public-url https://x.example --trusted-proxies 127.0.0.1/32,::1/128
has "explicit proxies" "$(user_unit kindevai)" "--trusted-proxies 127.0.0.1/32,::1/128\$"
fresh; export FAKE_UID=0; run control-plane --bin-dir "$HOME/b"; ok "system cp"
has "system cp user" "$KINDEV_INSTALL_UNIT_DIR/kindevai.service" "^User=kindevai\$"; called "cp user" "useradd --system"
fresh; export FAKE_OS=Darwin; run control-plane; ok "macos cp"; says "macos cp" "ai-platform serve"
fresh; HOME="$tmp/with space"; mkdir -p "$HOME"; run control-plane; fails "a path systemd cannot take"

# ---- behind Caddy (KIN-129) ----
snippet() { echo "$KINDEV_INSTALL_CADDY_DIR/conf.d/kindevai.caddy"; }
caddy_imports() { mkdir -p "$KINDEV_INSTALL_CADDY_DIR/conf.d"; printf 'old.example.com {\n}\nimport conf.d/*.caddy\n' >"$KINDEV_INSTALL_CADDY_DIR/Caddyfile"; }
fresh; run control-plane --with-caddy kindev.example.com; ok "with caddy"
has "caddy: unit" "$(user_unit kindevai)" "serve --addr 127.0.0.1:8080 .*--public-url https://kindev.example.com --trusted-proxies 127.0.0.1/32,::1/128\$"
says "caddy: snippet printed" "^kindev.example.com {"; says "caddy: snippet upstream" "reverse_proxy 127.0.0.1:8080"
[ ! -e "$(snippet)" ] || bad "caddy: wrote a file no Caddyfile imports"
fresh; run control-plane --with-caddy kindev.example.com --listen 127.0.0.1:9000; says "caddy: port" "reverse_proxy 127.0.0.1:9000"
fresh; caddy_imports; cp "$KINDEV_INSTALL_CADDY_DIR/Caddyfile" "$tmp/before"; run control-plane --with-caddy kindev.example.com; ok "caddy import"
has "caddy: snippet written" "$(snippet)" "^kindev.example.com {"; called "caddy: validated" "caddy validate"
cmp -s "$KINDEV_INSTALL_CADDY_DIR/Caddyfile" "$tmp/before" || bad "caddy: the Caddyfile was changed"
notcalled "caddy: the user reloads it" "reload caddy"; says "caddy: reload hint" "systemctl reload caddy"
fresh; caddy_imports; echo "# mine" >"$(snippet)"; run control-plane --with-caddy kindev.example.com; ok "caddy existing snippet"
[ "$(cat "$(snippet)")" = "# mine" ] || bad "caddy: an existing snippet was overwritten"
says "caddy: printed instead" "^kindev.example.com {"
fresh; caddy_imports; ln -s "$tmp/nowhere" "$(snippet)"; run control-plane --with-caddy kindev.example.com; ok "caddy dangling link"
[ ! -e "$tmp/nowhere" ] || bad "caddy: wrote through a symlink"
fresh; caddy_imports; export FAKE_CADDY_INVALID=1; run control-plane --with-caddy kindev.example.com; ok "caddy invalid"
[ ! -e "$(snippet)" ] || bad "caddy: left a snippet that breaks the configuration"
unset FAKE_CADDY_INVALID
fresh; printf '# import conf.d/*\n' >"$KINDEV_INSTALL_CADDY_DIR/Caddyfile"; mkdir "$KINDEV_INSTALL_CADDY_DIR/conf.d"; run control-plane --with-caddy kindev.example.com
[ ! -e "$(snippet)" ] || bad "caddy: a commented import counted"
for d in 'a b' 'x{y' 'https://x.example' '../x' ''; do fresh; run control-plane --with-caddy "$d"; fails "caddy domain '$d'"; done
fresh; run control-plane --with-caddy x.example --listen 0.0.0.0:8080; fails "caddy needs a loopback listener"
fresh; run control-plane --with-caddy x.example --listen 127.evil.example.com:8080; fails "a name that looks like loopback"
fresh; run control-plane --with-caddy x.example --public-url https://y.example; fails "caddy and another public url"
fresh; run runner --with-caddy x.example; fails "caddy on a runner"

# ---- upgrades (KIN-234) ----
ver() { "$1" version | awk '{ print ($1 == "ai-runner") ? $2 : $1 }'; }
latest() { export FAKE_LATEST="https://github.com/tr1gl1de/kindevai/releases/tag/v$1"; }
rbin() { echo "$HOME/.local/bin/ai-runner"; }
restarts() { grep -c "systemctl --user restart $1\$" "$FAKE_LOG"; }
fresh; run runner --upgrade; fails "--upgrade without an install"; says "--upgrade without an install" "nothing to upgrade"
fresh; : >"$HOME/tok"; run runner --server https://cp.example --token-file "$HOME/tok"; ok "runner 1.2.3"
latest 1.2.4; run runner --upgrade; ok "runner upgrade"; says "current -> target" "1.2.3 -> 1.2.4"
[ "$(ver "$(rbin)")" = 1.2.4 ] || bad "runner upgrade: binary not replaced"
[ "$(ver "$(rbin).prev")" = 1.2.3 ] || bad "runner upgrade: previous binary not kept"
called "health: active" "systemctl --user is-active --quiet kindevai-runner"; says "upgraded" "Upgraded"
quiet "no colour without a terminal" "$(printf '\033')"
r=$(restarts kindevai-runner); run runner; ok "same version again"; says "same version" "already"
[ "$(restarts kindevai-runner)" = "$r" ] || bad "same version: restarted anyway"
[ "$(grep -c "ai-runner enroll" "$FAKE_LOG")" = 1 ] || bad "upgrade enrolled again"
# Health check fails after the restart: the previous binary and unit come back.
fresh; run runner; ok "runner for rollback"; u=$(user_unit kindevai-runner); cp "$u" "$tmp/unit-before"
mkdir -p "$HOME/.local/share/kindevai-runner"; echo {} >"$HOME/.local/share/kindevai-runner/config.json"
sed -i 's/^TimeoutStopSec=.*/TimeoutStopSec=5s/' "$u"; cp "$u" "$tmp/unit-before"
latest 1.2.4; export FAKE_INACTIVE=1; run runner --upgrade; fails "unhealthy runner"; says "unhealthy runner" "rolled back"
[ "$(ver "$(rbin)")" = 1.2.3 ] || bad "rollback: the old binary is not back"
cmp -s "$u" "$tmp/unit-before" || bad "rollback: the old unit is not back"
unset FAKE_INACTIVE
fresh; run runner; ok "runner, then a restart loop"; mkdir -p "$HOME/.local/share/kindevai-runner"; echo {} >"$HOME/.local/share/kindevai-runner/config.json"
latest 1.2.4; export FAKE_NRESTARTS=1; run runner --upgrade; ok "restart counter steady"; unset FAKE_NRESTARTS
# A downloaded binary that does not run never replaces the installed one.
fresh; run runner; latest 1.2.5; run runner --upgrade; fails "broken binary"; says "broken binary" "does not run"
[ "$(ver "$(rbin)")" = 1.2.3 ] || bad "broken binary installed"
# Dry run: download and verify, show the plan, change nothing.
fresh; run runner; latest 1.2.4; cp "$(user_unit kindevai-runner)" "$tmp/u0"; : >"$FAKE_LOG"
run runner --upgrade --dry-run; ok "dry run"; says "dry run" "Dry run"; says "dry run plan" "1.2.3 -> 1.2.4"
[ "$(ver "$(rbin)")" = 1.2.3 ] || bad "dry run replaced the binary"
notcalled "dry run: no restart" "systemctl --user restart"; notcalled "dry run: no reload" "daemon-reload"; cmp -s "$(user_unit kindevai-runner)" "$tmp/u0" || bad "dry run changed the unit"
fresh; run runner --dry-run; ok "dry run of a fresh install"; [ ! -e "$(rbin)" ] || bad "dry run installed"
fresh; run runner --yes; ok "--yes"
# Unit merge: Kindevai-managed settings follow the template, the operator's flags and settings stay.
fresh; run runner; ok "runner for merge"; u=$(user_unit kindevai-runner)
sed -i -e 's#^\(ExecStart=.*\)$#\1 --max-parallel-steps 2 --measure-space#' -e 's/^TimeoutStopSec=.*/TimeoutStopSec=5s/' \
  -e 's/^Restart=.*/Restart=no/' "$u"
printf '%s\n' '[Service]' 'Environment=HTTPS_PROXY=http://proxy.internal:3128' 'LimitNOFILE=65536' >>"$u"
latest 1.2.4; run runner --upgrade; ok "merge"
has "merge: operator flags" "$u" "^ExecStart=$HOME/.local/bin/ai-runner run --data-dir $HOME/.local/share/kindevai-runner --self-update=user --max-parallel-steps 2 --measure-space\$"
has "merge: managed stop timeout" "$u" "^TimeoutStopSec=60s\$"; has "merge: managed restart" "$u" "^Restart=on-failure\$"
has "merge: operator env" "$u" "^Environment=HTTPS_PROXY=http://proxy.internal:3128\$"; has "merge: operator limit" "$u" "^LimitNOFILE=65536\$"
[ "$(grep -c '^ExecStart=' "$u")" = 1 ] || bad "merge: one ExecStart"
has "merge: backup" "$u.bak" "^TimeoutStopSec=5s\$"; says "merge: reported" "Updated $u"
cp "$u" "$tmp/merged"; run runner; ok "merge again"; cmp -s "$u" "$tmp/merged" || bad "merge is not idempotent"
says "merge: unchanged" "up to date"
# --ci-workloads on an existing unit is merged in, once, and a later plain run keeps it.
fresh; run runner; run runner --ci-workloads; ok "ci on an existing unit"; u=$(user_unit kindevai-runner)
[ "$(grep -c -- '--ci-workloads' "$u")" = 1 ] || bad "ci flag not merged once"; has "ci merged: restart" "$u" "^Restart=always\$"
run runner; ok "plain run on a ci unit"; [ "$(grep -c -- '--ci-workloads' "$u")" = 1 ] || bad "plain run dropped --ci-workloads"
# The data directory and binary of an existing install come from its unit.
fresh; : >"$HOME/tok"; run runner --server https://cp.example --token-file "$HOME/tok" --data-dir "$HOME/custom"; ok "custom data dir"
run runner; ok "custom data dir again"; quiet "custom data dir: enrolled" "Next: in the Dashboard"
has "custom data dir kept" "$(user_unit kindevai-runner)" "run --data-dir $HOME/custom"
# merge_unit on the system template (a real upgrade as root cannot run here: the fake system user owns nothing).
sed -n -e '/^unit_lines() {/,/^}/p' -e '/^merge_unit() {/,/^}/p' "$script" >"$tmp/merge.sh"
sys_new="$tmp/sys-new"; sys_old="$tmp/sys-old"
sed 's#ExecStart=.*#ExecStart=/opt/b/ai-runner run --data-dir /var/lib/kindevai-runner#' "$here/../deploy/runner/kindevai-runner.service" >"$sys_new"
sed -e 's#^Environment=KINDEV_RUNNER_CLI_HOME=.*#Environment=KINDEV_RUNNER_CLI_HOME=/srv/cli-home#' -e 's/^KillMode=.*/KillMode=mixed/' \
  -e 's/^User=.*/User=builder/' -e 's#^ExecStart=.*#ExecStart=/usr/local/bin/ai-runner run --data-dir=/srv/runner --allow-terminal#' \
  -e 's#^\[Service\]$#[Service]\nEnvironment=HTTPS_PROXY=http://proxy.internal:3128\nCPUQuota=200%#' -e '/^Wants=/d' \
  -e 's/^After=.*/After=network-online.target vpn.service/' "$sys_new" >"$sys_old"
printf '\n[X-Local]\nNote=kept\n' >>"$sys_old"
sed -i 's#^\(ExecStart=/usr/local/bin/ai-runner run .*\)$#ExecStart=\n\1#' "$sys_old" # a reset line first
(EXE=/opt/b/ai-runner; . "$tmp/merge.sh"; merge_unit "$sys_old" "$sys_new") >"$tmp/sys-merged" 2>"$tmp/out"
m="$tmp/sys-merged"
has "system merge: exec" "$m" "^ExecStart=/opt/b/ai-runner run --data-dir=/srv/runner --allow-terminal\$"
has "system merge: user" "$m" "^User=builder\$"; has "system merge: cli home" "$m" "^Environment=KINDEV_RUNNER_CLI_HOME=/srv/cli-home\$"
has "system merge: proxy" "$m" "^Environment=HTTPS_PROXY=http://proxy.internal:3128\$"; has "system merge: quota" "$m" "^CPUQuota=200%\$"
has "system merge: managed kill mode" "$m" "^KillMode=process\$"; has "system merge: after union" "$m" "^After=network-online.target vpn.service\$"
has "system merge: template key added" "$m" "^Wants=network-online.target\$"; has "system merge: own section" "$m" "^Note=kept\$"
[ "$(grep -c '^Environment=KINDEV_RUNNER_CLI_HOME' "$m")" = 1 ] || bad "system merge: one CLI home"
# KIN-255: turning CI workloads on over a unit of v0.1.0 that an operator edited: a continued ExecStart keeps its flags,
# extra groups stay next to docker, and a second run changes nothing.
sed -n '/^ci_unit() {/,/^}/p' "$script" >>"$tmp/merge.sh"
(MODE=system; CI_WORKLOADS=1; . "$tmp/merge.sh"; ci_unit <"$sys_new") >"$tmp/ci-new"
{
  printf '[Unit]\nDescription=kindevai Runner\nAfter=network-online.target\nAfter=vpn.service\n\n[Service]\nUser=kindevai-runner\nGroup=kindevai-runner\n'
  printf 'SupplementaryGroups=video\nSupplementaryGroups=render\nExecStart=/usr/local/bin/ai-runner run \\\n  --data-dir /srv/runner \\\n# the terminal, for support\n  --allow-terminal\nRestart=on-failure\nTimeoutStopSec=30s\n'
} >"$tmp/ci-old"
(EXE=/usr/local/bin/ai-runner; . "$tmp/merge.sh"; merge_unit "$tmp/ci-old" "$tmp/ci-new") >"$tmp/ci-merged" 2>"$tmp/out"
m="$tmp/ci-merged"
has "ci merge: continued ExecStart" "$m" "^ExecStart=/usr/local/bin/ai-runner run --data-dir /srv/runner --allow-terminal --ci-workloads\$"
has "ci merge: groups" "$m" "^SupplementaryGroups=docker video render\$"; has "ci merge: after" "$m" "^After=network-online.target docker.service vpn.service\$"
has "ci merge: restart" "$m" "^Restart=always\$"; has "ci merge: stop timeout" "$m" "^TimeoutStopSec=90s\$"
[ "$(grep -c -e '^ExecStart=' -e '^SupplementaryGroups=' "$m")" = 2 ] || bad "ci merge: one ExecStart and one SupplementaryGroups"
(EXE=/usr/local/bin/ai-runner; . "$tmp/merge.sh"; merge_unit "$m" "$tmp/ci-new") >"$tmp/ci-again" 2>"$tmp/out"
cmp -s "$m" "$tmp/ci-again" || bad "ci merge is not idempotent"
# A unit of comments only counts as empty, and one cut off after a backslash keeps what it has.
echo '# nothing' >"$tmp/ci-none"; (EXE=/usr/local/bin/ai-runner; . "$tmp/merge.sh"; merge_unit "$tmp/ci-none" "$tmp/ci-new") >"$tmp/ci-none.out"
has "ci merge: comments only" "$tmp/ci-none.out" "^ExecStart=.* --ci-workloads\$"
printf '[Service]\nExecStart=/usr/local/bin/ai-runner run --data-dir /srv/runner \\' >"$tmp/ci-cut"; (EXE=/usr/local/bin/ai-runner; . "$tmp/merge.sh"; merge_unit "$tmp/ci-cut" "$tmp/ci-new") >"$tmp/ci-cut.out"
has "ci merge: cut off" "$tmp/ci-cut.out" "^ExecStart=/usr/local/bin/ai-runner run --data-dir /srv/runner --ci-workloads\$"
# The data directory of a continued ExecStart is found too, so the runner keeps its registration.
fresh; : >"$HOME/tok"; run runner --server https://cp.example --token-file "$HOME/tok" --data-dir "$HOME/custom"; ok "continued unit: install"
u=$(user_unit kindevai-runner); sed -i 's# --data-dir# \\\n\# ours\n  --data-dir#' "$u"; run runner --ci-workloads; ok "continued unit: ci"; quiet "continued unit: enrolled" "Next: in the Dashboard"
has "continued unit: data dir kept" "$u" "^ExecStart=.* run --data-dir $HOME/custom .*--ci-workloads\$"
# An empty unit file is replaced by the template.
fresh; run runner; ok "runner for an empty unit"; : >"$(user_unit kindevai-runner)"; run runner; ok "empty unit"
has "empty unit: template" "$(user_unit kindevai-runner)" "^ExecStart=$HOME/.local/bin/ai-runner run --data-dir"
# Control Plane: upgrade, health check, rollback with the backup hint.
fresh; run control-plane; ok "cp 1.2.3"; latest 1.2.4; run control-plane --upgrade; ok "cp upgrade"
says "cp: current -> target" "1.2.3 -> 1.2.4"; says "cp: backup note" "backups"
[ "$(ver "$HOME/.local/bin/ai-platform")" = 1.2.4 ] || bad "cp upgrade: binary not replaced"
fresh; run control-plane; latest 1.2.4; export FAKE_UNHEALTHY=1.2.4; run control-plane --upgrade; fails "unhealthy cp"
says "unhealthy cp" "rolled back"; [ "$(ver "$HOME/.local/bin/ai-platform")" = 1.2.3 ] || bad "cp rollback"
fresh; run control-plane; mkdir -p "$HOME/.local/share/kindevai/backups"; : >"$HOME/.local/share/kindevai/backups/pre-migration-20261211T170405Z-v0061-to-v0062.db"
latest 1.2.4; export FAKE_UNHEALTHY=all; run control-plane --upgrade; fails "cp rollback also unhealthy"
says "restore hint" "pre-migration-20261211T170405Z-v0061-to-v0062.db"

# ---- KIN-635: explicit relative paths win over the existing unit's; only values read from a unit are filtered ----
fresh; run runner; ok "runner before a relative --bin-dir"
export FAKE_LATEST=https://github.com/tr1gl1de/kindevai/releases/tag/v1.2.4
(cd "$HOME" && sh "$script" runner --upgrade --bin-dir rel >"$tmp/out" 2>&1 </dev/null); rc=$?; ok "relative --bin-dir with a unit"
[ -x "$HOME/rel/ai-runner" ] || bad "relative --bin-dir dropped"
has "relative --bin-dir in the unit" "$(user_unit kindevai-runner)" "^ExecStart=$HOME/rel/ai-runner run"
fresh; run control-plane; ok "cp before a relative --data-dir"
(cd "$HOME" && sh "$script" control-plane --dry-run --data-dir rel-data >"$tmp/out" 2>&1 </dev/null); rc=$?; ok "relative --data-dir with a unit"
export FAKE_LATEST=https://github.com/tr1gl1de/kindevai/releases/tag/v1.2.4
(cd "$HOME" && sh "$script" control-plane --upgrade --data-dir rel-data >"$tmp/out" 2>&1 </dev/null); rc=$?; ok "cp upgrade with a relative --data-dir"
says "relative --data-dir kept" "backs its database up to $HOME/rel-data/backups"

# ---- KIN-635: "Nothing to do" only for a service that is already running and that this run did not change ----
# The first run writes the unit but cannot start it (not enrolled); the next one enrolls and must start the service.
fresh; run runner; ok "unit before enrollment"; : >"$HOME/tok"
run runner --server https://cp.example --token-file "$HOME/tok"; ok "enroll on the second run"
called "second run: enabled" "systemctl --user enable kindevai-runner"; called "second run: started" "systemctl --user restart kindevai-runner"
says "second run: fingerprint hint" "ai-runner fingerprint"; quiet "second run" "Nothing to do"
# Enrolled by hand, as the first run's hint says: the next run starts the stopped service.
fresh; run runner; mkdir -p "$HOME/.local/share/kindevai-runner"; echo {} >"$HOME/.local/share/kindevai-runner/config.json"
: >"$FAKE_LOG"
export FAKE_INACTIVE_UNTIL_RESTART=1; run runner; ok "enrolled by hand"; unset FAKE_INACTIVE_UNTIL_RESTART
called "enrolled by hand: started" "systemctl --user restart kindevai-runner"; says "enrolled by hand: fingerprint hint" "ai-runner fingerprint"
: >"$FAKE_LOG"; run runner; ok "running runner again"; says "running runner again" "Nothing to do"
notcalled "running runner again: no restart" "systemctl --user restart"
# The same on macOS (launchd).
fresh; export FAKE_OS=Darwin; run runner; ok "macos: unit before enrollment"; : >"$HOME/tok"
run runner --server https://cp.example --token-file "$HOME/tok"; ok "macos: enroll on the second run"
called "macos: started" "launchctl bootstrap"; says "macos: fingerprint hint" "ai-runner fingerprint"
: >"$FAKE_LOG"; export FAKE_INACTIVE=1; run runner; ok "macos: stopped runner"; called "macos: stopped runner started" "launchctl bootstrap"
unset FAKE_INACTIVE; : >"$FAKE_LOG"; run runner; says "macos: running runner" "Nothing to do"; notcalled "macos: running runner: no restart" "launchctl bootstrap"
# The Control Plane installed with --no-service, then as a service.
fresh; run control-plane --no-service; ok "cp binary only"; run control-plane; ok "cp service afterwards"
called "cp afterwards: enabled" "systemctl --user enable kindevai"; called "cp afterwards: started" "systemctl --user restart kindevai"
says "cp afterwards: setup token" "setup-token --data-dir"; quiet "cp afterwards" "Nothing to do"; quiet "cp afterwards" "Upgraded"
: >"$FAKE_LOG"; run control-plane; ok "running cp again"; says "running cp again" "Nothing to do"
notcalled "running cp again: no restart" "systemctl --user restart"
: >"$FAKE_LOG"; export FAKE_INACTIVE_UNTIL_RESTART=1; run control-plane; ok "stopped cp"; unset FAKE_INACTIVE_UNTIL_RESTART
called "stopped cp: started" "systemctl --user restart kindevai"

# ---- KIN-635: polkit before 0.106 (Ubuntu 22.04, Debian 11) does not read the installer's JavaScript rules ----
fresh; export FAKE_UID=0 FAKE_POLKIT=0.105 KINDEV_INSTALL_GROUP_FILE="$tmp/group$n"; echo "docker:x:998:" >"$KINDEV_INSTALL_GROUP_FILE"
run runner --ci-workloads --bin-dir "$HOME/b"; ok "old polkit"
says "old polkit: warned" "warning: polkit 0.105 is older than 0.106"; says "old polkit: CI slices" "cannot manage its CI runner slices"
[ ! -e "$KINDEV_INSTALL_POLKIT_DIR" ] || bad "old polkit: wrote rules nothing reads"
quiet "old polkit: no rule reported" "Wrote .*\.rules"
! grep -q -- '^ExecStart=.* --self-update' "$KINDEV_INSTALL_UNIT_DIR/kindevai-runner.service" || bad "old polkit: opted in to Dashboard updates"
has "old polkit: ci flag stays" "$KINDEV_INSTALL_UNIT_DIR/kindevai-runner.service" " --ci-workloads\$"
# A user service needs no polkit: nothing changes there.
fresh; export FAKE_POLKIT=0.105; run runner; ok "old polkit, user service"; quiet "old polkit, user service" polkit
has "old polkit, user opt-in" "$(user_unit kindevai-runner)" " --self-update=user\$"
for v in 0.106 121 broken; do
  fresh; export FAKE_UID=0 FAKE_POLKIT=$v; run runner --bin-dir "$HOME/b"; ok "polkit $v"; quiet "polkit $v" "older than 0.106"
  [ -f "$KINDEV_INSTALL_POLKIT_DIR/50-kindevai-runner-update.rules" ] || bad "polkit $v: no update rule"
  has "polkit $v: opt-in" "$KINDEV_INSTALL_UNIT_DIR/kindevai-runner.service" " --self-update=system\$"
done

# ---- packaging and robustness ----
fresh; sed '$d' "$script" >"$tmp/truncated.sh"; rc=0; sh "$tmp/truncated.sh" control-plane >"$tmp/out" 2>&1 || rc=$?
[ ! -s "$FAKE_LOG" ] || bad "a truncated download must run nothing"
fresh; rc=0; sh -s -- control-plane --no-service <"$script" >"$tmp/out" 2>&1 || rc=$?; ok "piped into sh"; cp_ready || bad "piped into sh"
: >"$tmp/out"
for t in '{{ .ProjectName }}_' '{{ .ProjectName }}-runner_'; do
  grep -qF "name_template: \"$t{{ .Version }}_{{ .Os }}_{{ .Arch }}\"" "$here/../.goreleaser.yaml" || bad "archive names differ from .goreleaser.yaml"
done

# ---- KIN-232: agent updates from the Dashboard (the update unit, the runner's opt-in, the polkit rule) ----
fresh; run runner; ok "user self-update"; uu=$(user_unit kindevai-runner-update)
has "user opt-in" "$(user_unit kindevai-runner)" "^ExecStart=$HOME/.local/bin/ai-runner run --data-dir $HOME/.local/share/kindevai-runner --self-update=user\$"
has "user update unit" "$uu" "^ExecStart=$HOME/.local/bin/ai-runner self-update --data-dir $HOME/.local/share/kindevai-runner --state-dir %S/kindevai-runner-update --unit kindevai-runner --user\$"
has "user update unit: oneshot" "$uu" "^Type=oneshot\$"; has "user update unit: stop grace (KIN-259)" "$uu" "^TimeoutStopSec=5min\$"
quiet "fresh install: no opt-in notice" "opted in to agent updates"; ! grep -q '^\[Install\]' "$uu" || bad "the update unit is enabled"
[ ! -e "$KINDEV_INSTALL_POLKIT_DIR" ] || bad "a user install wrote a polkit rule"
says "update unit reported" "Wrote $uu"
run runner; ok "user self-update again"; quiet "update unit unchanged" "Wrote $uu"
fresh; export FAKE_UID=0; run runner --bin-dir "$HOME/b"; ok "system self-update"
su="$KINDEV_INSTALL_UNIT_DIR/kindevai-runner-update.service"
has "system opt-in" "$KINDEV_INSTALL_UNIT_DIR/kindevai-runner.service" " --self-update=system\$"
has "system update unit" "$su" "^ExecStart=$HOME/b/ai-runner self-update --data-dir $KINDEV_INSTALL_STATE_DIR/kindevai-runner --state-dir /var/lib/kindevai-runner-update --unit kindevai-runner\$"
has "system update unit: state dir" "$su" "^StateDirectory=kindevai-runner-update\$"
has "system update unit: start budget (KIN-259)" "$su" "^TimeoutStartSec=45min\$"
has "system update unit: stop grace (KIN-259)" "$su" "^TimeoutStopSec=5min\$"
! grep -q '^User=' "$su" || bad "the system update unit must run as root"
p="$KINDEV_INSTALL_POLKIT_DIR/50-kindevai-runner-update.rules"
has "update polkit: user" "$p" 'subject.user === "kindevai-runner"'
has "update polkit: unit" "$p" 'action.lookup("unit") === "kindevai-runner-update.service"'
has "update polkit: start only" "$p" 'action.lookup("verb") === "start"'
! grep -q -e 'stop' -e 'restart' -e 'slice' "$p" || bad "update polkit allows more than starting the update unit"
[ ! -e "$KINDEV_INSTALL_POLKIT_DIR/50-kindevai-runner-slices.rules" ] || bad "the CI rule was written without --ci-workloads"
# An existing unit from before KIN-232 gains the opt-in once, keeping the operator's flags.
fresh; run runner; u=$(user_unit kindevai-runner); rm -f "$(user_unit kindevai-runner-update)"
sed -i 's# --self-update=user# --measure-space#' "$u"
run runner; ok "opt-in merged"; has "opt-in merged" "$u" " --measure-space --self-update=user\$"
says "opt-in notice (KIN-259)" "$u: opted in to agent updates from the Dashboard (--self-update=user)"
says "opt-in notice: how to opt out" "set --self-update= (empty)"
run runner; quiet "opt-in notice once" "opted in to agent updates"; [ "$(grep '^ExecStart=' "$u" | grep -o -- '--self-update' | wc -l)" -eq 1 ] || bad "opt-in merged twice"
[ -f "$(user_unit kindevai-runner-update)" ] || bad "upgrade did not add the update unit"
# An operator who opted out with another value keeps it (one --self-update flag).
sed -i 's#--self-update=user#--self-update=#' "$u"; run runner; ok "opt-out kept"
[ "$(grep '^ExecStart=' "$u" | grep -o -- '--self-update' | wc -l)" -eq 1 ] || bad "opt-out overridden"
# A dry run writes no update unit.
fresh; run runner; rm -f "$(user_unit kindevai-runner-update)"; latest 1.2.4; run runner --upgrade --dry-run; ok "dry run self-update"
says "dry run: update unit" "Would write $(user_unit kindevai-runner-update)"; [ ! -e "$(user_unit kindevai-runner-update)" ] || bad "dry run wrote the update unit"

[ "$fail" -ne 0 ] || echo "install.sh tests: ok"
exit "$fail"
