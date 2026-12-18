# Sourced by yt-comment.test.sh and task-time.test.sh (KIN-490): builds scripts/fakeyoutrack and starts it on a free
# port with writes recorded in $writes. Needs $tmp (a throwaway dir the caller removes) and $here (scripts dir).
# usage: start_fake "<work item types>"   -> sets YOUTRACK_URL, YOUTRACK_TOKEN, writes, fake_pid
start_fake() {
  [ -x "$tmp/fakeyoutrack" ] || (cd "$here/.." && CGO_ENABLED=0 go build -o "$tmp/fakeyoutrack" ./scripts/fakeyoutrack) || { echo "build failed"; exit 1; }
  local port; port=$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')
  writes="$tmp/writes"; : >"$writes"
  "$tmp/fakeyoutrack" -addr "127.0.0.1:$port" -writes "$writes" -types "$1" -failposts "$tmp/failpost" KIN=20 >/dev/null 2>"$tmp/fake.log" &   # stdout closed, or piped test runs never see EOF
  fake_pid=$!; fake_pids="${fake_pids:-} $fake_pid"
  for _ in $(seq 50); do curl -s --noproxy '*' -o /dev/null "http://127.0.0.1:$port/api/users/me" && break; sleep 0.1; done
  export YOUTRACK_URL="http://127.0.0.1:$port" YOUTRACK_TOKEN="perm:secret-token-value"
}
