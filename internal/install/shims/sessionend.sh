#!/usr/bin/env bash
# Director SessionEnd hook shim. Stable indirection to `director _hook sessionend`;
# forwards stdin (which carries session_id/cwd/reason for the fleet-row reap) and
# emits no control output: SessionEnd cannot block a session. Exits 0 even if the
# binary is missing so a broken hook never trips a session exit (§5.4, §13 t5).
# See sessionstart.sh for the shim-indirection rationale.
set -u

director_bin="${DIRECTOR_BIN:-}"
if [ -z "$director_bin" ]; then
  director_bin="$(command -v director 2>/dev/null)"
  case "$director_bin" in
    /*) ;;
    *)
      here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
      director_bin="$here/../bin/director"
      ;;
  esac
fi

if [ ! -x "$director_bin" ] && ! command -v "$director_bin" >/dev/null 2>&1; then
  exit 0
fi

exec "$director_bin" _hook sessionend
