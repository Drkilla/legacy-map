#!/usr/bin/env python3
import argparse
import json
import subprocess
import sys
import threading
import time


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--bin", required=True)
    parser.add_argument("--dir", required=True)
    parser.add_argument("--serve-arg", action="append", default=[])
    parser.add_argument("--step", action="append", nargs=2, metavar=("TOOL", "JSON_ARGS"), default=[])
    parser.add_argument("--wait-before", type=float, default=0.5)
    parser.add_argument("--max-chars", type=int, default=1500)
    args = parser.parse_args()

    proc = subprocess.Popen(
        [args.bin, "serve", args.dir, *args.serve_arg],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        bufsize=1,
    )
    stderr_lines = []

    def pump_stderr():
        for line in proc.stderr:
            stderr_lines.append(f"{time.monotonic() - t0:7.2f}s {line.rstrip()}")

    t0 = time.monotonic()
    threading.Thread(target=pump_stderr, daemon=True).start()

    next_id = [0]

    def rpc(method, params=None, notify=False):
        msg = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            msg["params"] = params
        if not notify:
            next_id[0] += 1
            msg["id"] = next_id[0]
        proc.stdin.write(json.dumps(msg) + "\n")
        proc.stdin.flush()
        if notify:
            return None
        while True:
            line = proc.stdout.readline()
            if not line:
                raise RuntimeError("server closed stdout")
            resp = json.loads(line)
            if resp.get("id") == msg["id"]:
                return resp

    rpc("initialize", {"protocolVersion": "2025-03-26", "capabilities": {}, "clientInfo": {"name": "e2e", "version": "0"}})
    rpc("notifications/initialized", notify=True)
    time.sleep(args.wait_before)

    for tool, raw in args.step:
        if tool == "sleep":
            time.sleep(float(raw))
            continue
        started = time.monotonic()
        resp = rpc("tools/call", {"name": tool, "arguments": json.loads(raw)})
        elapsed = time.monotonic() - started
        text = ""
        if "result" in resp:
            text = "".join(c.get("text", "") for c in resp["result"].get("content", []))
        else:
            text = json.dumps(resp.get("error"))
        print(f"=== {tool} {raw} ({elapsed:.1f}s, {len(text)} chars)")
        print(text[: args.max_chars] + ("…[cut at %d chars]" % args.max_chars if len(text) > args.max_chars else ""))

    proc.stdin.close()
    try:
        proc.wait(timeout=5)
    except subprocess.TimeoutExpired:
        proc.kill()
    time.sleep(0.2)
    print("=== legacy-map stderr")
    print("\n".join(stderr_lines))


if __name__ == "__main__":
    sys.exit(main())
