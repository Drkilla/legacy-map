#!/usr/bin/env python3
import resource
import subprocess
import sys
import time

if len(sys.argv) < 3:
    sys.exit("usage: measure.py <stdout-file> <cmd> [args...]")

out_path, cmd = sys.argv[1], sys.argv[2:]
started = time.monotonic()
with open(out_path, "wb") as out:
    rc = subprocess.call(cmd, stdout=out)
elapsed = time.monotonic() - started
usage = resource.getrusage(resource.RUSAGE_CHILDREN)
print(f"[measure] rc={rc} elapsed={elapsed:.2f}s max_rss={usage.ru_maxrss / 1024:.1f} MiB user={usage.ru_utime:.2f}s sys={usage.ru_stime:.2f}s", file=sys.stderr)
sys.exit(rc)
