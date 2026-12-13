# The installed runner's service as systemd reads it (KIN-255, KIN-317): the unit and its drop-ins, without comments,
# continued lines joined, no spaces around "=". Put before preflight.sh and install.sh, so the plan the Owner confirms
# and the install judge the server alike. Only reads. A doubt counts as "no": the Owner is then asked.
unit=/etc/systemd/system/kindevai-runner.service
unit_lines() {
  cat "$unit" "$unit.d"/*.conf 2>/dev/null | sed -e '/^[[:space:]]*[#;]/d' |
    sed -e ':a' -e '/\\$/{' -e '$!N' -e 's/[[:space:]]*\\\n[[:space:]]*/ /' -e 'ta' -e 's/[[:space:]]*\\$//' -e '}' |
    sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*=[[:space:]]*/=/' | tr '\t' ' '
}
# The ExecStart systemd uses has --ci-workloads.
runner_has_ci_workloads() {
  [ -e "$unit" ] || return 1
  case " $(unit_lines | grep '^ExecStart=.' | tail -n 1) " in
    *' --ci-workloads '* | *' --ci-workloads=true '*) return 0 ;;
  esac
  return 1
}
# The service can already use Docker: it runs as root, or as a user with the docker group.
runner_has_docker() {
  [ -e "$unit" ] || return 1
  user=$(unit_lines | sed -n 's/^User=//p' | tail -n 1)
  case $user in '' | root | 0) return 0 ;; esac
  # "SupplementaryGroups=" alone resets the list.
  groups=$(unit_lines | awk '/^SupplementaryGroups=/ { v = substr($0, 21); g = (v == "") ? "" : g " " v } /^Group=/ { m = substr($0, 7) } END { print g, m }')
  case " $groups $(id -nG "$user" 2>/dev/null || true) " in
    *' docker '*) return 0 ;;
  esac
  return 1
}
