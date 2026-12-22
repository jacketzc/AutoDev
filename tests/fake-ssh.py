#!/usr/bin/env python3
"""An isolated peer, with faults before and after durable acceptance."""
import json
import os
from pathlib import Path
import subprocess
import sys

assert sys.argv[1:3] == ["-T", "--"] and sys.argv[4:] == ["autodev", "_receive"]
peer = sys.argv[3]
assert peer in ("left", "right")
root = Path(os.environ["TEST_PEERS"]) / peer
data = sys.stdin.buffer.read()
request = json.loads(data.split(b"\n", 1)[0])
assert b"secret@" not in data
if request["Action"] == "reply" and (root/"intercept").exists():
    (root/"intercept").unlink()
    (root/"late.json").write_bytes(data)
    sys.exit(255)
if (root / "offline").exists():
    sys.exit(255)
env = dict(os.environ, XDG_DATA_HOME=str(root/"data"), XDG_CONFIG_HOME=str(root/"config"),
           LOCALAPPDATA=str(root/"data"), APPDATA=str(root/"config"), TEST_LOG=str(root/"turns"))
for key in ("AUTODEV_ROLE", "AUTODEV_SESSION", "AUTODEV_BIN"):
    env.pop(key, None)
if (root/"arm").exists() and request["Action"] in ("submit", "reply"):
    env["PATH"] = str(root/"gate") + os.pathsep + env["PATH"]
if (root/"deliver").exists():
    (root/"deliver").unlink()
    late = subprocess.check_output([env["TEST_BINARY"], "_receive"],
                                   input=(root/"late.json").read_bytes(), env=env, cwd=root)
    (root/"delivered.json").write_bytes(late)
with (root/"actions").open("a") as log:
    print(request["Action"], file=log)
if request.get("Size"):
    with (root/"uploads").open("a") as log:
        print(request["Base"], file=log)
    if (root/"truncate").exists():
        (root/"truncate").unlink()
        data = data[:-10]
if (root/"slow").exists():
    import time
    time.sleep(8)
answer = subprocess.check_output([env["TEST_BINARY"], "_receive"], input=data, env=env, cwd=root)
if (root/"lose").exists():
    (root/"lose").unlink()
    sys.exit(255)
sys.stdout.buffer.write(answer)
