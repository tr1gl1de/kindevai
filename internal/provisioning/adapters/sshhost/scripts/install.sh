# Kindevai provisioning install (KIN-210, KB KIN-A-30 §4.3). Runs as root through `sh -c` after the Owner confirmed
# the plan. Arguments (validated by the Control Plane): $1 server URL, $2 release version or "", $3 system packages
# to install or "", $4 "yes" to enroll, $5 "yes" when the Owner allowed the runner access to Docker. stdin: the one-time enrollment token line, then the runner installer.
# Never: Docker daemon restarts or daemon.json, other containers, firewall, SSH configuration, OS upgrades, reboots.
set -eu
exec 2>&1 # one stream for the job log
umask 077
server=$1 version=$2 packages=$3 enroll=$4 docker_access=$5
IFS= read -r token || token=''
# The installer gives the runner's service access to Docker, which is equivalent to root. The plan said it has that already
# unless the Owner was asked; if the service changed since the check, stop before anything does (KIN-317).
if [ "$docker_access" != yes ] && ! { runner_has_ci_workloads && runner_has_docker; }; then
  echo "kindevai: the runner's service changed since the check and would get access to Docker; check the machine again"
  exit 1
fi
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cat >"$dir/installer.sh"
# The plan was made at the preflight; install only what is still missing now (e.g. Docker installed meanwhile).
todo=''
for p in $packages; do
  case $p in
    docker.io) command -v docker >/dev/null 2>&1 && continue ;;
    ca-certificates) [ -r /etc/ssl/certs/ca-certificates.crt ] && continue ;;
    *) command -v "$p" >/dev/null 2>&1 && continue ;;
  esac
  todo="$todo $p"
done
if [ -n "$todo" ]; then
  echo "kindevai: installing$todo from the distribution's repositories"
  # No prompts, keep changed configuration files, wait for a running unattended-upgrades, and never let needrestart
  # restart services (that could restart an existing Docker daemon).
  export DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l NEEDRESTART_SUSPEND=1
  apt-get -q -o DPkg::Lock::Timeout=300 update
  # shellcheck disable=SC2086 # a list of validated package names
  apt-get install -y -q --no-install-recommends -o DPkg::Lock::Timeout=300 -o Dpkg::Options::=--force-confold $todo
fi
set -- runner --ci-workloads
[ -z "$version" ] || set -- "$@" --version "$version"
if [ "$enroll" = yes ]; then
  printf '%s\n' "$token" >"$dir/token"
  set -- "$@" --server "$server" --token-file "$dir/token"
fi
token=''
echo "kindevai: installing the runner"
sh "$dir/installer.sh" "$@"
# The installer merges --ci-workloads into an existing unit (KIN-255); an ExecStart in a drop-in can still hide it.
if runner_installed && ! runner_has_ci_workloads; then
  echo "kindevai: the runner is installed, but its service starts without --ci-workloads."
  echo "kindevai: add the flag to ExecStart in /etc/systemd/system/kindevai-runner.service.d/ (or remove the override there), then run this again"
  exit 1
fi
echo "kindevai: provisioning finished"
