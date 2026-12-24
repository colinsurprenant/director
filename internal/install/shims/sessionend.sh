#!/usr/bin/env bash
# Director SessionEnd hook shim. Stable indirection to `director _hook sessionend`;
# forwards stdin (which carries session_id/cwd/reason for the fleet-row reap) and
# emits no control output: SessionEnd cannot block a session. Exits 0 even if the
# binary is missing so a broken hook never trips a session exit (§5.4, §13 t5).
# See sessionstart.sh for the shim-indirection rationale.
set -u

director_bin="${DIRECTOR_BIN:-}"
if [ -z "$director_bin" ]; then
  director_bin="${BASH_SOURCE[0]%"${BASH_SOURCE[0]##*/}"}../bin/director"
  set -f
  IFS=:
  for dir in ${PATH:-}; do
    case "$dir" in
      /*)
        if [ -f "$dir/director" ] && [ -x "$dir/director" ]; then
          director_bin="$dir/director"
          break
        fi
        ;;
    esac
  done
  unset IFS
  set +f
fi

if [ ! -x "$director_bin" ] && ! command -v "$director_bin" >/dev/null 2>&1; then
  exit 0
fi

exec "$director_bin" _hook sessionend
