# Kindevai provisioning preflight (KIN-210, KB KIN-A-30 §4.2). Runs as root through `sh -c` and only READS: it
# writes no file, installs, starts, stops or reconfigures nothing (scripts_test.go checks the forbidden commands).
# Output: one key=value per line, ending with end=ok; the Control Plane treats every value as untrusted.
set -u
export LC_ALL=C
kv() { printf '%s=%s\n' "$1" "$2"; }
have() { command -v "$1" >/dev/null 2>&1; }
osr() { [ -r /etc/os-release ] && sed -n "s/^$1=//p" /etc/os-release | head -n 1 | tr -d "\"'"; }
t() { timeout 15 "$@" 2>/dev/null; } # a hung Docker daemon must not hang the check

kv hostname "$(cat /proc/sys/kernel/hostname 2>/dev/null)"
kv os_id "$(osr ID)"
kv os_version "$(osr VERSION_ID)"
kv os_name "$(osr PRETTY_NAME)"
kv kernel "$(uname -r)"
kv arch "$(uname -m)"
kv cpu_model "$(sed -n 's/^model name[[:space:]]*: //p' /proc/cpuinfo | head -n 1)"
threads=$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 0)
kv cpu_threads "$threads"
cores=$(awk -F: '/^physical id/ { p = $2 } /^core id/ { c[p ":" $2] = 1 } END { n = 0; for (k in c) n++; print n }' /proc/cpuinfo)
[ "${cores:-0}" -gt 0 ] 2>/dev/null || cores=$threads
kv cpu_cores "$cores"
awk '/^MemTotal:/ { print "mem_total_kib=" $2 } /^MemAvailable:/ { print "mem_available_kib=" $2 }
     /^SwapTotal:/ { print "swap_total_kib=" $2 } /^SwapFree:/ { print "swap_free_kib=" $2 }' /proc/meminfo
df -Pk / | awk 'NR == 2 { print "disk_total_kib=" $2; print "disk_free_kib=" $4 }'
kv load "$(cut -d ' ' -f 1-3 /proc/loadavg)"

# One-second samples: CPU, the busiest disk and every interface's throughput.
cpu1=$(head -n 1 /proc/stat)
disk1=$(awk '$3 !~ /^(loop|ram|sr|dm-)/ { print $3, $13 }' /proc/diskstats)
net1=$(awk -F'[: ]+' 'NR > 2 { sub(/^ +/, ""); print }' /proc/net/dev)
sleep 1
cpu2=$(head -n 1 /proc/stat)
disk2=$(awk '$3 !~ /^(loop|ram|sr|dm-)/ { print $3, $13 }' /proc/diskstats)
net2=$(awk -F'[: ]+' 'NR > 2 { sub(/^ +/, ""); print }' /proc/net/dev)
printf '%s\n%s\n' "$cpu1" "$cpu2" | awk '{ idle = $5 + $6; tot = 0; for (i = 2; i <= NF; i++) tot += $i
  if (NR == 1) { i1 = idle; t1 = tot } else { d = tot - t1; printf "cpu_busy_pct=%d\n", (d > 0 ? 100 * (d - (idle - i1)) / d : 0) } }'
printf '%s\n--\n%s\n' "$disk1" "$disk2" | awk '$1 == "--" { s = 1; next } !s { a[$1] = $2; next }
  ($1 in a) { d = ($2 - a[$1]) / 10; if (d > m) m = d } END { printf "disk_busy_pct=%d\n", (m > 100 ? 100 : m) }'
printf '%s\n--\n%s\n' "$net1" "$net2" | awk -F'[: ]+' '$1 == "--" { s = 1; next } !s { rx[$1] = $2; tx[$1] = $10; next }
  ($1 in rx) && $1 != "lo" { printf "net=%s %d %d\n", $1, $2 - rx[$1], $10 - tx[$1] }'

if [ -d /run/systemd/system ]; then kv systemd yes; else kv systemd no; fi
if have apt-get; then kv apt yes; else kv apt no; fi
if [ -f /sys/fs/cgroup/cgroup.controllers ]; then kv cgroup_v2 yes; else kv cgroup_v2 no; fi
if have docker; then
  kv docker "$(t docker version --format '{{.Server.Version}}' || t docker --version | sed 's/^Docker version \([^,]*\).*/\1/')"
  kv compose "$(t docker compose version --short)"
  kv containers_running "$(t docker ps -q | wc -l)"
  kv managed_workloads "$(t docker ps -aq --filter label=io.kindevai.managed=true | wc -l)"
else
  kv docker ''
  kv compose ''
fi
if runner_installed; then
  kv agent_installed yes
  if runner_has_ci_workloads; then kv agent_ci_workloads yes; else kv agent_ci_workloads no; fi
  if runner_has_docker; then kv agent_docker_access yes; else kv agent_docker_access no; fi
else
  kv agent_installed no
fi
if [ -f /var/lib/kindevai-runner/config.json ]; then kv agent_enrolled yes; else kv agent_enrolled no; fi
kv agent_state "$(t systemctl is-active kindevai-runner || true)"
reach() {
  if ! have curl; then echo unknown; elif curl -sS -o /dev/null --max-time 8 "$1" 2>/dev/null; then echo yes; else echo no; fi
}
kv github "$(reach https://github.com)"
kv registry "$(reach https://ghcr.io/v2/)"
for c in curl git tar; do have "$c" || kv missing "$c"; done
[ -r /etc/ssl/certs/ca-certificates.crt ] || kv missing ca-certificates
kv end ok
