"""Check the CLI and pair with a one-shot loopback bridge in an isolated home."""

import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile

binary, tag = sys.argv[1:]
version = tag.removeprefix("v")
reported = subprocess.check_output([binary, "--version"], text=True, timeout=10)
if reported.strip() != f"clawgo {version}":
    sys.exit(f"unexpected version: {reported!r}")

with tempfile.TemporaryDirectory() as home, socket.socket() as bridge:
    bridge.settimeout(10)
    bridge.bind(("127.0.0.1", 0))
    bridge.listen()
    address = "127.0.0.1:%d" % bridge.getsockname()[1]
    args = [binary, "pair", "-bridge", address, "-node-id", "test-node", "-state", ""]
    with subprocess.Popen(args, env={**os.environ, "HOME": home}) as node:
        try:
            conn, _ = bridge.accept()
            with conn:
                conn.settimeout(10)
                with conn.makefile("rb") as reader:
                    request = json.loads(reader.readline())
                if (request["type"], request["nodeId"], request["version"]) != (
                    "pair-request", "test-node", version
                ):
                    sys.exit("unexpected pairing request")
                conn.sendall(b'{"type":"pair-ok","token":"fixture"}\n')
            if node.wait(timeout=10):
                sys.exit("pairing failed")
        finally:
            if node.poll() is None:
                node.kill()
    state = json.loads((Path(home) / ".clawdbot/clawgo.json").read_text())
    if state["nodeId"] != "test-node" or state["token"] != "fixture":
        sys.exit("pairing state was not saved")
print(f"clawgo {version} passed loopback pairing")
