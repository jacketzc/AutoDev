#!/usr/bin/env python3
"""Deterministic Codex stand-in for CLI, Git and lifecycle tests."""
import json
import os
from pathlib import Path
import subprocess
import sys
import time
import uuid

args = sys.argv[1:]

def emit(record):
    print(json.dumps(record), flush=True)

def check_proxy_roots(tree, develop=False):
    assert "--add-dir" not in args
    key = "sandbox_workspace_write.writable_roots="
    roots = [json.loads(value[len(key):]) for flag, value in zip(args, args[1:])
             if flag == "-c" and value.startswith(key)]
    assert Path(tree).samefile(Path.cwd()) and (Path(tree).name == "integration" or Path(tree).name.startswith("verify-"))
    expected = [str(Path(tree).parent)]
    if os.name == "nt" and develop:
        expected.append(str(Path(os.environ["LOCALAPPDATA"])/"autodev"/"runtime"))
    assert roots == [expected], roots

# When armed by fake SSH, intercept the Runner's worktree check before
# startManaged. The receiver itself and all Git operations still use real Git.
if args[0] == "-C" and os.getenv("TEST_GIT"):
    if os.getenv("TEST_VERIFY_GATE") and "--show-toplevel" in args:
        gate = Path(os.environ["TEST_VERIFY_GATE"])
        (gate/"loaded").touch()
        deadline = time.monotonic() + 20
        while not (gate/"release").exists():
            assert time.monotonic() < deadline
            time.sleep(.02)
    if os.getenv("AUTODEV_ROLE") == "proxy" and "--show-toplevel" in args:
        arm = Path(os.environ["TEST_LOG"]).parent/"arm"
        if arm.exists():
            arm.rename(arm.with_name("ready"))
            runs = Path(args[1]).parent/"runs"
            deadline = time.monotonic() + 20
            while not any(runs.glob("*/stop.json")):
                assert time.monotonic() < deadline
                time.sleep(.02)
    sys.exit(subprocess.call([os.environ["TEST_GIT"], *args]))

if args[0] == "--version":
    print("codex-cli fixture")
elif args[0] == "app-server":
    for line in sys.stdin:
        request = json.loads(line)
        method = request["method"]
        if "id" not in request:
            continue
        out = {}
        if method == "model/list":
            if request["params"].get("cursor") == "next":
                out = {"data": [{"model":"strong","description":"Complex tasks",
                                 "supportedReasoningEfforts":[{"reasoningEffort":"high"}]}]}
            else:
                out = {"data": [{"model":"hidden","hidden":True},
                                {"model":"general","description":"Everyday coding",
                                 "supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"medium"}]}],
                       "nextCursor":"next"}
        if method == "thread/start":
            check_proxy_roots(request["params"]["cwd"])
            out = {"thread": {"id": str(uuid.uuid4()), "cwd": request["params"]["cwd"]}}
        emit({"id": request["id"], "result": out})
elif args[0] == "resume":
    check_proxy_roots(args[args.index("-C") + 1])
    if expected := os.getenv("AUTODEV_TEST_START_DIR"):
        instructions = next(arg.split("=", 1)[1] for arg in args if arg.startswith("developer_instructions="))
        actual = json.loads(instructions)
        prefix = "The user started AutoDev in "
        if expected == "absent":
            assert prefix not in actual
        else:
            assert prefix + json.dumps(expected) in actual
    Path(os.environ["AUTODEV_TEST_TRACE"]).open("a").write(args[-1] + "\n")
    if sentinel := os.getenv("AUTODEV_TEST_PROXY_EXIT"):
        while not Path(sentinel).exists():
            time.sleep(.05)
    print("Token usage: total=2 input=0 output=2")
    print("To continue this session, run:")
    print(f"  \x1b[36mcodex resume {args[-1]}\x1b[39m")
    print(f"Or run \x1b[36mcodex resume\x1b[39m and select AutoDev {os.environ['AUTODEV_SESSION']}.")
    sys.exit(int(os.getenv("AUTODEV_TEST_PROXY_EXIT_CODE", "0")))
elif args[0] == "exec":
    prompt = sys.stdin.read()
    if os.getenv("AUTODEV_TEST_INIT_FAILURE"):
        sys.exit("failed to initialize in-process app-server client: Access denied (os error 5)")
    if prompt == "BEFORE_EVENT":
        Path(os.environ["TEST_LOG"]+".started").touch()
        time.sleep(30)
    thread = args[-2] if args[1] == "resume" else str(uuid.uuid4())
    emit({"type": "thread.started", "thread_id": thread})
    emit({"type": "turn.started"})
    if os.getenv("AUTODEV_ROLE") == "proxy":
        check_proxy_roots(Path.cwd(), prompt.startswith("Mode: develop."))
        with Path(os.environ["TEST_LOG"]).open("a") as log:
            print(thread, file=log)
        if "HOLD" in prompt:
            child = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(30)"])
            Path(os.environ["TEST_LOG"]+".pid").write_text(str(child.pid))
            child.wait()
        message = "verified " + prompt
        if "VERIFY_M2" in prompt:
            if "DLL_INIT_FAILURE" in prompt:
                emit({"type":"item.completed","item":{"type":"command_execution",
                      "exit_code":-1073741502,"aggregated_output":"","status":"failed"}})
            assert subprocess.run([os.environ["AUTODEV_BIN"],"agent","start","worker","--task","illegal",
                                   "--backend-defaults","--prompt","forbidden"]).returncode != 0
            for action in (["desktop","grant","--scope","ui"],["desktop","run","--","anything"],["serve","--desktop"]):
                assert subprocess.run([os.environ["AUTODEV_BIN"],*action],capture_output=True).returncode != 0
            message = "DONE\nChecked git HEAD " + subprocess.check_output(["git","rev-parse","HEAD"],text=True)
        if "ASK_M2" in prompt:
            assert (Path.cwd().parent/"materials"/"spec.txt").stat().st_size > 1024*1024
            message = "QUESTION\nWhich platform?"
        if "TOOLS" in prompt:
            binary = os.environ["AUTODEV_BIN"]
            def tool(*argv):
                return json.loads(subprocess.check_output([binary, "agent", *argv]))
            task = prompt.split("Delegation: ")[1].split(".")[0] if "Mode: develop" in prompt else "local"
            work = ["start","worker","--task",task,"--model","general","--effort","medium","--prompt","fixture"]
            if "REPAIR" in prompt:
                work[-1] = "repair"
                work.append("--fix")
            worker = tool(*work)["id"]
            assert tool("wait","--timeout","15s",worker)[0]["Result"]["Exit"] == 0
            review = tool("start","reviewer","--for",worker,"--model","strong","--effort","high","--prompt","review")["id"]
            assert tool("wait","--timeout","15s",review)[0]["Result"]["Review"]["Verdict"] == "PASS"
            if "Mode: develop" in prompt:
                subprocess.run([binary,"git","integrate","--from",worker,"--review",review],
                               check=True, stdout=sys.stderr)
                message = "DONE\nWorker check and independent review complete."
            for argv in [["remote","list"],["session","record","--kind","acceptance"],
                         ["session","grant-remedy",os.environ["AUTODEV_SESSION"]]]:
                assert subprocess.run([binary,*argv]).returncode != 0
        Path(args[args.index("-o")+1]).write_text(message)
        emit({"type":"turn.completed"})
        sys.exit(0)
    if "HOLD" in prompt or os.getenv("AUTODEV_TEST_HOLD"):
        time.sleep(30)
    if "AFTER_PROXY_EXIT" in prompt:
        time.sleep(1)
    if "FAIL_RUNTIME" in prompt:
        emit({"type": "turn.failed"})
        sys.exit(4)
    out = Path(args[args.index("-o") + 1])
    if "--output-schema" in args:
        schema = json.loads(Path(args[args.index("--output-schema")+1]).read_text())
        assert schema["properties"]["verdict"]["enum"][0]=="PASS"
        if "BROKEN_REPORT" in prompt:
            out.write_text("invalid JSON")
        elif "KNOWN_DEFECT" in prompt:
            out.write_text(json.dumps({"verdict":"CHANGES_REQUIRED","verification":"compared contents",
                                       "findings":[{"severity":"major","summary":"fixture mismatch","evidence":"line 1"}]}))
        else:
            out.write_text(json.dumps({"verdict":"PASS","findings":[],"verification":"compared contents"}))
    else:
        task = prompt.split("Task ID: ", 1)[1].splitlines()[0]
        path = "shared.txt" if "CONFLICT" in prompt else task + ".txt"
        Path(path).write_text(prompt.splitlines()[-1] + "\n")
        if "NO_COMMIT" not in prompt:
            subprocess.run(["git","add",path],check=True)
            subprocess.run(["git","commit","-qm","worker change"],check=True)
        out.write_text("Ran a fixture check.")
    emit({"type":"future_event"})
    if "MISSING_TERMINAL" in prompt:
        emit({"type":"item.completed"})
        sys.exit(0)
    emit({"type":"turn.completed"})
else:
    sys.exit(2)
