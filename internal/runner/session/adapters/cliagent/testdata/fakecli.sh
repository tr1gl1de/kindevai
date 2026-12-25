#!/bin/sh
# Fake AI CLI for the cliagent tests: records its argv, environment and stdin into $FAKE_OUT, then replays the
# recorded stream $FAKE_STREAM and exits with $FAKE_EXIT. FAKE_MODE changes the ending:
#   hang     - after the stream, ignore SIGTERM and wait (the adapter must SIGKILL the group)
#   leftover - leave a grandchild holding stdout open after exiting
#   stderr   - print $FAKE_STDERR to stderr
#   outputs  - leave a report and a symlink to /etc/passwd in $KINDEV_OUTPUTS
# `features list` prints $FAKE_FEATURES (Codex), or fails with FAKE_FEATURES_FAIL.
# `--version` alone prints $FAKE_VERSION (default 2.1.337) the way Claude Code does.
printf '%s\n' "$@" > "$FAKE_OUT/argv"
env > "$FAKE_OUT/env"
pwd -P > "$FAKE_OUT/pwd"
if [ "$1" = "features" ]; then
	[ -n "${FAKE_FEATURES_FAIL:-}" ] && exit 2
	printf '%s\n' "${FAKE_FEATURES:-}"
	exit 0
fi
if [ "$1" = "--version" ]; then echo "${FAKE_VERSION:-2.1.337} (Claude Code)"; exit 0; fi
cat > "$FAKE_OUT/stdin"
if [ -n "$FAKE_STREAM" ]; then cat "$FAKE_STREAM"; fi
case "$FAKE_MODE" in
hang)
	trap '' TERM
	while :; do sleep 1; done
	;;
leftover)
	sleep 300 &
	echo $! > "$FAKE_OUT/leftover"
	;;
stderr)
	printf '%s\n' "$FAKE_STDERR" >&2
	;;
outputs)
	printf 'report' > "$KINDEV_OUTPUTS/report.md"
	ln -s /etc/passwd "$KINDEV_OUTPUTS/passwd"
	if [ -n "${KINDEV_TRACKER_ACTIONS:-}" ]; then
		printf '{"version":1,"actions":[]}' > "$KINDEV_TRACKER_ACTIONS"
	fi
	;;
esac
exit "${FAKE_EXIT:-0}"
