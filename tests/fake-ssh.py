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
request = json.loads(data)
assert b"secret@" not in data
if (root / "offline").exists():
    sys.exit(255)
env = dict(os.environ, XDG_DATA_HOME=str(root/"data"), XDG_CONFIG_HOME=str(root/"config"),
           LOCALAPPDATA=str(root/"data"), APPDATA=str(root/"config"), TEST_LOG=str(root/"turns"))
for key in ("AUTODEV_ROLE", "AUTODEV_SESSION", "AUTODEV_BIN"):
    env.pop(key, None)
with (root/"actions").open("a") as log:
    print(request["Action"], file=log)
answer = subprocess.check_output([env["TEST_BINARY"], "_receive"], input=data, env=env, cwd=root)
if (root/"lose").exists():
    (root/"lose").unlink()
    sys.exit(255)
sys.stdout.buffer.write(answer)
