#!/usr/bin/env python3
"""ptyrun.py [--wait-for FILE REGEX GRACE] MAX_SECONDS -- CMD...

Run CMD on a fresh pseudo-terminal and send it no keystrokes. The session lives
until MAX_SECONDS have passed, or, with --wait-for, until a line of FILE matches
REGEX (the capture hook's fired.log, polled) plus GRACE seconds. Then SIGHUP,
which ends an interactive Claude Code session the way closing its terminal does
(SessionEnd fires, reason "other"); SIGKILL only if it is still alive 8 s later.
The pty byte stream goes to stdout, the exit status to stderr.

Why a pty and no keystrokes: an interactive run is an interactive process
(CLAUDE_CODE_SESSION_ATTENDED=1), started with its prompt as an argument, so the
attendance variables the hooks see are the ones a person's session has.
"""
import fcntl
import os
import pty
import re
import select
import signal
import struct
import sys
import termios
import time


def usage():
    sys.stderr.write(__doc__)
    sys.exit(2)


args = sys.argv[1:]
wait_file = wait_re = None
grace = 0.0
if args and args[0] == "--wait-for":
    if len(args) < 4:
        usage()
    wait_file, wait_re, grace = args[1], re.compile(args[2], re.M), float(args[3])
    args = args[4:]
if len(args) < 3 or args[1] != "--":
    usage()
max_secs = float(args[0])
cmd = args[2:]

pid, fd = pty.fork()
if pid == 0:
    os.execvp(cmd[0], cmd)
fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 140, 0, 0))

out = sys.stdout.buffer
start = time.time()
end = start + max_secs
matched_at = None
rc = None


def drain(timeout):
    try:
        r, _, _ = select.select([fd], [], [], timeout)
        if r:
            data = os.read(fd, 65536)
            if data:
                out.write(data)
                out.flush()
            return bool(data)
    except OSError:
        return False
    return True


def reap():
    p, st = os.waitpid(pid, os.WNOHANG)
    return st if p else None


while time.time() < end:
    if not drain(0.5):
        pass
    rc = reap()
    if rc is not None:
        break
    if wait_file and matched_at is None:
        try:
            with open(wait_file, "r", errors="replace") as f:
                if wait_re.search(f.read()):
                    matched_at = time.time()
        except OSError:
            pass
    if matched_at is not None and time.time() >= matched_at + grace:
        break

if rc is None:
    os.kill(pid, signal.SIGHUP)
    deadline = time.time() + 8
    while time.time() < deadline:
        drain(0.3)
        rc = reap()
        if rc is not None:
            break
    if rc is None:
        os.kill(pid, signal.SIGKILL)
        os.waitpid(pid, 0)
        rc = -9

how = "matched" if matched_at is not None else ("exited" if time.time() < end else "timeout")
sys.stderr.write("ptyrun status=%s ended=%s after=%.0fs\n" % (rc, how, time.time() - start))
