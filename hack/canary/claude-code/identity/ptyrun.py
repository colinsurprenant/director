#!/usr/bin/env python3
"""ptyrun.py [--wait-for FILE REGEX GRACE] MAX_SECONDS -- CMD...

Run CMD on a fresh pseudo-terminal and send it no keystrokes. The session lives
until MAX_SECONDS have passed, or, with --wait-for, until a line of FILE matches
REGEX (the capture hook's fired.log, polled) plus GRACE seconds. Then SIGHUP,
which ends an interactive Claude Code session the way closing its terminal does
(SessionEnd fires, reason "other"); SIGKILL only if it is still alive 8 s later.
The pty byte stream goes to stdout, one status line to stderr.

Exit status (what the caller sees; the child's own status is in the stderr line,
`status=` raw as waitpid gave it, `child=` decoded):
    0    ptyrun ended the session itself after a --wait-for match (the child then
         dies of the SIGHUP, 129, by design)
  124    ptyrun ended the session at MAX_SECONDS (no match, or none asked for)
  N      the child exited on its own with code N (128+signal for a signal)
  127    CMD could not be executed
  125    the pty could not be set up
    2    usage error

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

EXIT_CAP = 124
EXIT_PTY = 125
EXIT_EXEC = 127


def usage():
    sys.stderr.write(__doc__)
    sys.exit(2)


def decode(st):
    """A waitpid status as the shell would report it: the exit code, or 128+signal."""
    if os.WIFEXITED(st):
        return os.WEXITSTATUS(st)
    if os.WIFSIGNALED(st):
        return 128 + os.WTERMSIG(st)
    return 1


args = sys.argv[1:]
wait_file = wait_re = None
grace = 0.0
try:
    if args and args[0] == "--wait-for":
        if len(args) < 4:
            usage()
        wait_file, wait_re, grace = args[1], re.compile(args[2], re.M), float(args[3])
        args = args[4:]
    if len(args) < 3 or args[1] != "--":
        usage()
    max_secs = float(args[0])
except (ValueError, re.error):
    usage()
cmd = args[2:]

# A pipe that closes on a successful exec: the child writes to it only when the exec
# fails, so "cannot run CMD" is told apart from a CMD that exits 127 itself.
exec_r, exec_w = os.pipe()
try:
    pid, fd = pty.fork()
except OSError as e:
    sys.stderr.write("ptyrun: cannot set up a pty: %s\n" % e)
    sys.exit(EXIT_PTY)
if pid == 0:
    try:
        os.execvp(cmd[0], cmd)
    except Exception as e:  # any failure to exec; the parent reports it
        try:
            os.write(exec_w, ("%s: %s" % (cmd[0], e)).encode("utf-8", "replace"))
        except OSError:
            pass
    os._exit(EXIT_EXEC)
os.close(exec_w)
exec_err = os.read(exec_r, 4096)
os.close(exec_r)
if exec_err:
    os.waitpid(pid, 0)
    sys.stderr.write("ptyrun: cannot execute %s\n" % exec_err.decode("utf-8", "replace"))
    sys.exit(EXIT_EXEC)
try:
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 140, 0, 0))
except OSError as e:
    sys.stderr.write("ptyrun: cannot set up the pty (window size): %s\n" % e)
    os.kill(pid, signal.SIGKILL)
    os.waitpid(pid, 0)
    sys.exit(EXIT_PTY)

out = sys.stdout.buffer
start = time.time()
end = start + max_secs
matched_at = None
child_st = None  # the waitpid status of the child, once it has exited
ended = None     # "exited" (the child ended on its own), "matched" or "timeout" (ptyrun ended it)
killed = False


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
    drain(0.5)
    child_st = reap()
    if child_st is not None:
        ended = "exited"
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

if ended is None:
    ended = "matched" if matched_at is not None else "timeout"
    try:
        os.kill(pid, signal.SIGHUP)
    except OSError:
        pass
    deadline = time.time() + 8
    while time.time() < deadline:
        drain(0.3)
        child_st = reap()
        if child_st is not None:
            break
    if child_st is None:
        os.kill(pid, signal.SIGKILL)
        _, child_st = os.waitpid(pid, 0)
        killed = True

decoded = decode(child_st)
if ended == "exited":
    code = decoded
elif ended == "matched":
    code = 0
else:
    code = EXIT_CAP
sys.stderr.write("ptyrun status=%s child=%s ended=%s after=%.0fs%s exit=%s\n" % (
    child_st, decoded, ended, time.time() - start, " killed=yes" if killed else "", code))
sys.exit(code)
