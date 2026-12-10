# Kindevai provisioning install (KIN-210, KB KIN-A-30 §4.3). Runs as root through `sh -c` after the Owner confirmed
# the plan. Arguments (validated by the Control Plane): $1 server URL, $2 release version or "", $3 system packages
# to install or "", $4 "yes" to enroll. stdin: the one-time enrollment token line, then the runner installer.
# Never: Docker daemon restarts or daemon.json, other containers, firewall, SSH configuration, OS upgrades, reboots.
set -eu
exec 2>&1 # one stream for the job log
umask 077
server=$1 version=$2 packages=$3 enroll=$4
IFS= read -r token || token=''
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
cat >"$dir/installer.sh"
if [ -n "$packages" ]; then
  echo "kindevai: installing $packages from the distribution's repositories"
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q
  # shellcheck disable=SC2086 # a list of validated package names
  apt-get install -y -q --no-install-recommends $packages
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
echo "kindevai: provisioning finished"
