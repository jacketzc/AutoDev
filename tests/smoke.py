#!/usr/bin/env python3
"""Run with python3 tests/smoke.py ./dist/autodev."""
import concurrent.futures
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

windows = os.name == "nt"
binary = Path(sys.argv[1]).resolve()
with tempfile.TemporaryDirectory(prefix="autodev-smoke-") as temp:
    root = Path(temp).resolve()
    repo = root / ("中文 Repo & Project" if windows else "repo")
    repo.mkdir()
    bin_dir = root / "bin"
    bin_dir.mkdir()
    if windows:
        subprocess.run(["go", "build", "-o", bin_dir / "codex.exe",
                        Path(__file__).with_name("fake_windows.go")], check=True)
    else:
        shutil.copy2(Path(__file__).with_name("fake-codex.py"), bin_dir / "codex")
    trace = root / "proxy-trace"
    env = dict(os.environ, PATH=str(bin_dir)+os.pathsep+os.environ["PATH"],
               XDG_DATA_HOME=str(root/"data"), XDG_CONFIG_HOME=str(root/"config"),
               AUTODEV_TEST_TRACE=str(trace), GIT_AUTHOR_NAME="Fixture", GIT_AUTHOR_EMAIL="fixture@example.invalid",
               GIT_COMMITTER_NAME="Fixture", GIT_COMMITTER_EMAIL="fixture@example.invalid")
    if windows:
        env.update(LOCALAPPDATA=env["XDG_DATA_HOME"], APPDATA=env["XDG_CONFIG_HOME"],
                   AUTODEV_TEST_PYTHON=sys.executable,
                   AUTODEV_TEST_SCRIPT=str(Path(__file__).with_name("fake-codex.py").resolve()),
                   PYTHONUTF8="1")
    for key in ["AUTODEV_SESSION","AUTODEV_ROLE","AUTODEV_CONFIG_FILE"]:
        env.pop(key,None)
    sessions = root/"data/autodev/sessions"
    def invoke(*args,cwd=repo,session=None,ok=True,program=str(binary)):
        local = env.copy()
        if session:
            local["AUTODEV_SESSION"] = session
        process = subprocess.run([program,*args],cwd=cwd,env=local,text=True,capture_output=True,timeout=25)
        assert (process.returncode==0)==ok,(args,process.returncode,process.stdout,process.stderr)
        return (process.stdout if ok or process.stdout else process.stderr).strip()
    def git(*args,cwd=repo):
        return invoke(*args,cwd=cwd,program="git")
    def cli(*args,**kwargs):
        return json.loads(invoke(*args,**kwargs))
    def new(cwd=repo):
        before=set(sessions.glob("*"))
        invoke(cwd=cwd)
        return (set(sessions.glob("*"))-before).pop().name
    def start(session,task,prompt="WORKS",*args):
        return cli("agent","start","worker","--task",task,"--prompt",prompt,*args,session=session)["id"]
    def wait(session,run):
        response=cli("agent","wait","--timeout","9s",run,session=session)
        if isinstance(response,dict) and response.get("timed_out"):
            status=cli("agent","status",run,session=session)
            logs=sessions/session/"runs"/run
            tails={name:(logs/name).read_bytes()[-4096:].decode(errors="replace")
                   for name in ("stdout","stderr","runner.stderr","result.json")
                   if (logs/name).is_file()}
            raise AssertionError(f"agent wait timed out: {response!r}; status={status!r}; logs={tails!r}")
        assert isinstance(response,list) and len(response)==1 and response[0]["ID"]==run,response
        return response[0]
    def preview_wait(session,run):
        for _ in range(75):
            status=cli("preview","status",run,session=session)["execution"]
            if status["Status"]=="finished":
                return status
            time.sleep(.1)
        raise AssertionError(status)
    git("init","-b","main")
    (repo/"README").write_text("base\n")
    git("add",".")
    git("commit","-m","baseline")
    (repo/"nested").mkdir()
    (repo/"README").write_text("user draft\n")
    (repo/"untracked").write_text("user asset\n")
    first=new(repo/"nested")
    second=new()
    if windows:
        assert first in invoke("status", cwd=repo.with_name(repo.name.swapcase()))
    assert first!=second
    assert set(trace.read_text().splitlines())=={json.loads((sessions/id/"state.json").read_text())["Proxy"] for id in (first,second)}
    tree=sessions/first/"integration"
    assert (tree/"README").read_text()=="base\n"
    assert (repo/"README").read_text()=="user draft\n" and not (tree/"untracked").exists()
    thread = json.loads((sessions/first/"state.json").read_text())["Proxy"]
    native_output = (
        "Token usage: total=2 input=0 output=2\n"
        "To continue this session, run:\n"
        f"  \x1b[36mcodex resume {thread}\x1b[39m\n"
        f"Or run \x1b[36mcodex resume\x1b[39m and select AutoDev {first}.\n"
    ).encode()
    resume_hint = f"\nTo continue with AutoDev, run:\n  autodev resume {first}\n".encode()
    for child_exit, status, error in [(0, 0, b""), (4, 1, b"autodev: exit status 4\n")]:
        resumed = subprocess.run([str(binary), "resume", first], cwd=repo,
                                 env=dict(env, AUTODEV_TEST_PROXY_EXIT_CODE=str(child_exit)),
                                 capture_output=True, timeout=25)
        assert resumed.returncode == status, resumed
        assert resumed.stdout.replace(b"\r\n", b"\n") == native_output, resumed.stdout
        assert resumed.stderr == resume_hint + error, resumed.stderr
        assert trace.read_text().splitlines()[-1] == thread

    unrelated = root / "unrelated"
    unrelated.mkdir()
    git("init", "-b", "main", cwd=unrelated)
    git("commit", "--allow-empty", "-m", "baseline", cwd=unrelated)
    assert "autodev resume --all" in invoke("resume", cwd=unrelated, ok=False)
    global_env = dict(env, AUTODEV_SESSION=second)
    global_args = [str(binary), "resume", "--all"]
    listing = subprocess.run(global_args, cwd=unrelated, env=global_env, input="",
                             text=True, capture_output=True, timeout=25)
    assert listing.returncode == 1 and "select a session" in listing.stderr, listing
    rows = [line.split() for line in listing.stderr.splitlines() if "  codex  " in line]
    assert {row[1] for row in rows} == {first, second}, listing.stderr
    assert json.dumps(str(repo), ensure_ascii=False) in listing.stderr, listing.stderr
    number = next(row[0].removesuffix(".") for row in rows if row[1] == first)
    for choice in (number, first):
        resumed = subprocess.run(global_args, cwd=unrelated, env=global_env, input=choice+"\n",
                                 text=True, capture_output=True, timeout=25)
        assert resumed.returncode == 0, resumed
        assert trace.read_text().splitlines()[-1] == thread

    # Race workers from different sessions, then lower the shared limit with
    # higher-numbered/other-project leases still running.
    holds=[]
    try:
        with concurrent.futures.ThreadPoolExecutor(max_workers=5) as pool:
            calls=[pool.submit(subprocess.run,[str(binary),"agent","start","worker","--task",f"hold{i}","--prompt","HOLD"],cwd=repo,
                               env=dict(env,AUTODEV_SESSION=first if i%2 else second),capture_output=True,text=True,timeout=15) for i in range(5)]
        for i,call in enumerate(calls):
            process=call.result()
            if process.returncode==0:
                holds.append((first if i%2 else second,json.loads(process.stdout)["id"]))
            else:
                assert "worker_slots_busy" in process.stdout,process
        assert len(holds)==3,holds
        config=root/"config/autodev/config.toml"
        config.parent.mkdir(parents=True)
        held_review=cli("agent","start","reviewer","--head","HEAD","--base","HEAD","--prompt","HOLD",session=second)["id"]
        (config).write_text("max_workers = 1\n")
        invoke("agent","start","worker","--task","lowered","--prompt","HOLD",session=first,ok=False)
        assert cli("agent","status",held_review,session=second)["execution"]["Status"] in {"starting","running"}
        cli("agent","stop",held_review,session=second)
        assert wait(second,held_review)["Result"]["Stopped"]
        config.unlink()
    finally:
        for sid,run in holds:
            cli("agent","stop",run,session=sid)
            assert wait(sid,run)["Result"]["Stopped"]

    third=new()
    reviewing=[]
    try:
        for session in (first,second):
            hold=cli("agent","start","reviewer","--head","HEAD","--base","HEAD","--prompt","HOLD",session=session)["id"]
            reviewing.append((session,hold))
        error=invoke("agent","start","reviewer","--head","HEAD","--base","HEAD","--prompt","HOLD",session=third,ok=False)
        assert "reviewer_slots_busy" in error,error
        env["AUTODEV_ROLE"]="proxy"
        try:
            fault=start(third,"runtime-error","FAIL_RUNTIME","--backend-defaults","--effort","high")
        finally:
            env.pop("AUTODEV_ROLE")
        fallback=wait(third,fault)
        assert "-m" not in fallback["Args"] and 'model_reasoning_effort="high"' in fallback["Args"]
        failed=fallback["Result"]
        assert failed["Exit"]==4 and failed["Turn"]=="turn.failed"
        follow=start(third,"runtime-recovered","WORKS")
        assert wait(third,follow)["Result"]["Exit"]==0
    finally:
        for session,hold in reviewing:
            cli("agent","stop",hold,session=session)
            assert wait(session,hold)["Result"]["Stopped"]

    original_request="Preserve the recovery request heading.\nCurrent request:\nMISSING_TERMINAL"
    incomplete=start(third,"incomplete",original_request,"--model","fixture-model","--effort","low")
    missing=wait(third,incomplete)
    logs=sessions/third/"runs"/incomplete
    assert missing["Status"]=="finished" and missing["Result"]["Exit"]==0 and not missing["Result"]["Turn"].endswith("completed")
    assert missing["Recovery"]=={"Backend":"codex","NativeID":missing["Result"]["Thread"],
                                  "LastEvent":"item.completed","Logs":str(logs)}
    assert (logs/"message").read_text()=="Ran a fixture check."
    assert "usable worker HEAD" in invoke("agent","start","reviewer","--for",incomplete,"--prompt","review",
                                         session=third,ok=False)
    # Simulate a lost Runner result, leaving the native evidence intact.
    (logs/"result.json").unlink()
    interrupted=cli("agent","status",incomplete,session=third)["execution"]
    assert interrupted["Status"]=="interrupted" and "cause unknown" in interrupted["Issue"]
    assert interrupted["Recovery"]==missing["Recovery"] and "Result" not in interrupted
    listed=next(state for state in cli("agent","status",session=third) if state["ID"]==incomplete)
    assert listed=={"ID":incomplete,"Role":"worker","Task":"incomplete","Status":"interrupted",
                    "Issue":interrupted["Issue"],"NativeID":interrupted["Recovery"]["NativeID"],
                    "LastEvent":"item.completed","Logs":str(logs)}
    assert cli("agent","result",incomplete,session=third)["execution"]==interrupted
    assert cli("agent","wait","--any",incomplete,session=third)==interrupted
    # A failed no-charge continuation must leave the same native thread resumable.
    for legacy in (False,True):
        if legacy:
            worker_record=logs/"run.json"
            record=json.loads(worker_record.read_text())
            record.pop("WorkerRequestKey")
            worker_record.write_text(json.dumps(record))
        for operation in (("resume",incomplete),("start","worker","--task","incomplete")):
            for changed_request in ("new defect work","MISSING_TERMINAL"):
                assert "runtime recovery keeps" in invoke("agent",*operation,"--prompt",changed_request,
                                                          session=third,ok=False)
    broken=root/("broken.exe" if windows else "missing-interpreter")
    broken.write_text("#!/no-such-autodev-interpreter\n")
    broken.chmod(0o700)
    config.write_text(f'[agents.codex]\nexecutable = "{broken.as_posix()}"\n')
    try:
        failed_retry=cli("agent","resume",incomplete,"--prompt",original_request,session=third)["id"]
        assert wait(third,failed_retry)["Result"]["BeforeLaunch"]
        # Also model a Runner spawn failure that recorded only an error.
        failed_result=sessions/third/"runs"/failed_retry/"result.json"
        evidence=json.loads(failed_result.read_text())
        evidence.pop("BeforeLaunch")
        failed_result.write_text(json.dumps(evidence))
    finally:
        config.unlink()
    env["AUTODEV_TEST_HOLD"]="1"
    try:
        retry=cli("agent","resume",incomplete,"--effort","high","--prompt",original_request,session=third)["id"]
    finally:
        env.pop("AUTODEV_TEST_HOLD")
    try:
        listing=cli("agent","status",session=third)
        assert listing[0]["ID"]==retry and listing[0]["Status"] in {"starting","running"}
        assert "Model" not in listing[0] and "Args" not in listing[0]
        timeout=cli("agent","wait","--timeout","0s",retry,session=third)
        assert timeout["timed_out"] and not timeout["finished"],timeout
        duplicate=invoke("agent","resume",incomplete,"--prompt","duplicate",session=third,ok=False)
        assert "resource_busy" in duplicate
    finally:
        # The recovery case below needs a launched Worker, not a pre-launch stop.
        receipt = sessions/third/"runs"/retry/"worker-started"
        deadline = time.monotonic() + 10
        while not receipt.exists() and time.monotonic() < deadline:
            time.sleep(.05)
        cli("agent","stop",retry,session=third)
        stopped=wait(third,retry)
    assert receipt.exists(), stopped
    assert stopped["Result"]["Stopped"] and stopped["Round"]==0
    assert stopped["Resume"]==missing["Recovery"]["NativeID"]
    assert stopped["Model"]=="fixture-model" and stopped["Effort"]=="high"

    # A terminal native event may race with a stop while the Runner drains.
    stopped_logs=sessions/third/"runs"/retry
    stopped_stdout=(stopped_logs/"stdout").read_bytes()
    stopped_result=(stopped_logs/"result.json").read_bytes()
    (stopped_logs/"stdout").write_text(
        json.dumps({"type":"thread.started","thread_id":stopped["Resume"]})+"\n"+
        json.dumps({"type":"turn.completed"})+"\n")
    (stopped_logs/"result.json").unlink()
    try:
        retry_after_stop=cli("agent","resume",retry,"--prompt",original_request,session=third)["id"]
        assert wait(third,retry_after_stop)["Round"]==0
    finally:
        (stopped_logs/"stdout").write_bytes(stopped_stdout)
        (stopped_logs/"result.json").write_bytes(stopped_result)

    # A launched CLI may exit before emitting thread.started. Only the
    # original request may retry without a repair, and capture must wait.
    env["AUTODEV_TEST_INIT_FAILURE"]="1"
    try:
        startup=start(third,"handoff","NO_COMMIT")
    finally:
        env.pop("AUTODEV_TEST_INIT_FAILURE")
    fault=wait(third,startup)
    result=fault["Result"]
    assert result["Exit"]==1 and not result["Thread"] and not result["Turn"],fault
    assert result["Head"]==fault["Base"] and not result["Dirty"]
    startup_log=sessions/third/"runs"/startup
    assert not (startup_log/"stdout").read_bytes()
    assert b"Access denied (os error 5)" in (startup_log/"stderr").read_bytes()
    error=invoke("agent","capture",startup,"--commit-message","premature","--","handoff.txt",session=third,ok=False)
    assert "completed worker turn" in error,error
    assert "runtime recovery keeps" in invoke("agent","start","worker","--task","handoff",
                                              "--prompt","changed request",session=third,ok=False)
    handoff=start(third,"handoff","NO_COMMIT")
    dirty=wait(third,handoff)
    assert dirty["Round"]==0 and dirty["Tree"]==fault["Tree"] and dirty["Result"]["Turn"]=="turn.completed"
    assert dirty["Result"]["Dirty"] and dirty["Result"]["Head"]==dirty["Base"]
    worktree=Path(dirty["Tree"])
    (worktree/"local-note").write_text("keep this uncommitted")
    error=invoke("agent","capture",handoff,"--commit-message","bad scope","--","../outside",session=third,ok=False)
    assert "path inside" in error
    captured=cli("agent","capture",handoff,"--commit-message","capture worker outcome","--","handoff.txt",session=third)
    assert captured["captured"]==git("rev-parse","HEAD",cwd=worktree)
    assert git("diff-tree","--no-commit-id","--name-only","-r","HEAD",cwd=worktree)=="handoff.txt"
    assert (worktree/"local-note").read_text()=="keep this uncommitted"
    invoke("agent","capture",handoff,"--commit-message","should not commit twice","--","local-note",session=third,ok=False)

    limited=start(third,"limited","FIRST_DEFECT")
    wait(third,limited)
    for step in ("SECOND_DEFECT","THIRD_DEFECT"):
        limited=cli("agent","resume",limited,"--fix","--prompt",step,session=third)["id"]
        wait(third,limited)
    error=invoke("agent","resume",limited,"--fix","--prompt","should be blocked",session=third,ok=False)
    assert "exhausted" in error
    limited=cli("agent","resume",limited,"--remedy","try a different root cause","--prompt","STILL_DEFECTIVE",session=third)["id"]
    remaining=wait(third,limited)
    error=invoke("agent","resume",limited,"--remedy","another approach","--prompt","should be blocked",session=third,ok=False)
    assert "already been used" in error
    assert (Path(remaining["Tree"])/"limited.txt").read_text()=="STILL_DEFECTIVE\n"
    assert not (sessions/third/"integration/limited.txt").exists()
    unrelated=start(third,"unrelated","PASSING")
    wait(third,unrelated)
    cli("git","integrate","--from",unrelated,"--reason","independent verified fixture",session=third)

    for operation in [("resume", limited), ("start", "worker", "--task", "limited")]:
        assert "--fix or --remedy" in invoke("agent",*operation,"--prompt","bypass",
                                             session=third,ok=False)
    defective_review=cli("agent","start","reviewer","--for",limited,"--prompt","KNOWN_DEFECT",
                         session=third)["id"]
    old_review=wait(third,defective_review)
    assert old_review["Result"]["Review"]["Verdict"]=="CHANGES_REQUIRED"

    env["AUTODEV_ROLE"]="proxy"
    try:
        assert "maintainer command" in invoke("session","grant-remedy",third,"--task","limited",
                                              ok=False)
    finally:
        env.pop("AUTODEV_ROLE")
    # The real Proxy lease is authoritative even with a cleared role.
    sentinel=root/"exit-grant-proxy"
    process=subprocess.Popen([binary,"resume",third],cwd=repo,
                             env=dict(env,AUTODEV_TEST_PROXY_EXIT=str(sentinel)),
                             stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
    try:
        for _ in range(100):
            if cli("status",third)["proxy_status"]=="active":
                break
            time.sleep(.02)
        else:
            raise AssertionError("Proxy did not acquire its native lease")
        assert "exit the native Proxy" in invoke("session","grant-remedy",third,"--task","limited",
                                                ok=False)
    finally:
        sentinel.touch()
        assert process.wait(timeout=10)==0
    cli("session","grant-remedy",third,"--task","limited","--count","2")
    assert cli("status",third)["remedy_allowances"]["limited"]=={"Granted":2,"Used":0,"Remaining":2}

    # Emulate legacy rounds and interruption after persisting the reservation
    # but before creating a Runner. Both histories survive session resume.
    limited_task=sessions/third/"tasks/limited.json"
    history=json.loads(limited_task.read_text())
    for entry in history["Rounds"]:
        entry.pop("Run")
    for orphan in ("orphaned-launch","orphaned-runner"):
        history["Rounds"].append({"Number":len(history["Rounds"])+1,"Kind":"authorized","Remedy":True,
                                  "Reason":"interrupted before launch","Run":orphan})
    runner_dir=sessions/third/"runs/orphaned-runner"
    runner_dir.mkdir()
    (runner_dir/"runner.json").write_text("{}")
    (runner_dir/"stdout").touch()
    limited_task.write_text(json.dumps(history))
    invoke("resume",third)

    # LookPath succeeds, but the Runner cannot start the native executable.
    overlay=root/"worker-launch.toml"
    config.write_text(f'[agents.codex]\nexecutable = "{broken.as_posix()}"\n')
    try:
        failed=cli("agent","start","worker","--task","limited","--remedy","authorized approach",
                   "--prompt","launch failure",session=third)["id"]
        assert wait(third,failed)["Result"]["BeforeLaunch"]
    finally:
        config.unlink()
    for i in range(2):
        limited=cli("agent","resume",limited,"--remedy",f"authorized approach {i}",
                    "--prompt",f"AUTHORIZED_{i}",session=third)["id"]
        assert wait(third,limited)["Result"]["Exit"]==0
        if i==0:
            first_granted=sessions/third/"runs"/limited
            assert (first_granted/"worker-started").exists()
            saved_result=(first_granted/"result.json").read_bytes()
            (first_granted/"result.json").unlink()
        invoke("resume",third)
    assert "no maintainer grant remains" in invoke("agent","resume",limited,"--remedy","extra",
                                                  "--prompt","blocked",session=third,ok=False)
    (first_granted/"result.json").write_bytes(saved_result)
    assert "prior candidate failed review" in invoke("git","integrate","--from",limited,
                                                      "--reason","bypass",session=third,ok=False)

    # Another grant uses the same task and retains both the grant and repair histories.
    cli("session","grant-remedy",third,"--task","limited")
    limited=cli("agent","start","worker","--task","limited","--remedy","renewed authorization",
                "--prompt","RENEWED",session=third)["id"]
    wait(third,limited)
    assert "no maintainer grant remains" in invoke("agent","resume",limited,"--remedy","extra",
                                                  "--prompt","blocked",session=third,ok=False)
    history=json.loads(limited_task.read_text())
    assert history["RemedyGrants"]==[2,1]
    assert cli("status",third)["remedy_allowances"]["limited"]=={"Granted":3,"Used":3,"Remaining":0}
    assert [r.get("Kind") for r in history["Rounds"]]==[None,None,None]+["authorized"]*6
    assert wait(third,defective_review)==old_review

    # Take over after the budget is exhausted, including after a Proxy resume.
    hold_review=cli("agent","start","reviewer","--for",limited,"--prompt","HOLD",session=third)["id"]
    try:
        assert "resource_busy" in invoke("session","round","--task","limited",session=third,ok=False)
    finally:
        cli("agent","stop",hold_review,session=third)
        wait(third,hold_review)
    def proxy_repair(session, task, source):
        reservation=cli("session","round","--task",task,session=session)
        invoke("resume",session)
        assert cli("session","round","--task",task,session=session)==reservation
        assert "commit the Proxy repair" in invoke("agent","capture",source,"--proxy-repair",
                                                   session=session,ok=False)
        cleanup=next(item for item in cli("clean",session) if item["Task"]==task)
        assert cleanup["Outcome"]=="retained" and "Proxy repair in progress" in cleanup["Reason"]
        assert "Proxy repair in progress" in invoke("agent","start","worker","--task",task,
                                                   "--remedy","attempt","--prompt","blocked",
                                                   session=session,ok=False)
        assert "Proxy repair in progress" in invoke("agent","start","reviewer","--for",source,
                                                   "--prompt","blocked",session=session,ok=False)
        source_state=wait(session,source)
        worker_tree=Path(source_state["Tree"])
        # Moving to an older checked-in result does not qualify as a repair.
        prior=git("rev-parse","HEAD^",cwd=worker_tree)
        git("reset","--hard",prior,cwd=worker_tree)
        assert "commit the Proxy repair" in invoke("agent","capture",source,"--proxy-repair",
                                                   session=session,ok=False)
        git("reset","--hard",reservation["Head"],cwd=worker_tree)
        (worker_tree/f"{task}.txt").write_text("PROXY FIX\n")
        git("add",f"{task}.txt",cwd=worker_tree)
        git("commit","-m","Proxy fix",cwd=worker_tree)
        repaired=cli("agent","capture",source,"--proxy-repair",session=session)
        assert repaired["id"]==reservation["Run"]
        assert wait(session,repaired["id"])["Captured"]==git("rev-parse","HEAD",cwd=worker_tree)
        assert wait(session,source)==source_state
        return repaired["id"]

    proxy_fixed=proxy_repair(third,"limited",limited)
    assert "prior candidate failed review" in invoke("git","integrate","--from",proxy_fixed,
                                                      "--reason","bypass",session=third,ok=False)
    reviewed=cli("agent","resume",defective_review,"--for",proxy_fixed,"--prompt","verify repair",
                 session=third)["id"]
    assert wait(third,reviewed)["Result"]["Review"]["Verdict"]=="PASS"
    cli("git","integrate","--from",proxy_fixed,"--review",reviewed,session=third)
    assert wait(third,defective_review)==old_review

    overlay.write_text("max_review_retries = 0\n")
    env["AUTODEV_CONFIG_FILE"]=str(overlay)
    try:
        zero=start(third,"zero","DEFECT")
        wait(third,zero)
        for flag in [("--fix",),("--remedy","automatic")]:
            assert "disabled" in invoke("agent","resume",zero,*flag,"--prompt","blocked",
                                         session=third,ok=False)
        abandoned=cli("session","round","--task","zero",session=third)
        cancelled=cli("session","round","--task","zero","--cancel",session=third)
        assert cancelled["Run"]==abandoned["Run"] and cancelled["Cancelled"]
        zero=proxy_repair(third,"zero",zero)
        cli("session","grant-remedy",third,"--task","zero")
        zero=cli("agent","start","worker","--task","zero","--remedy","explicitly granted",
                 "--prompt","ZERO_FIXED",session=third)["id"]
        assert wait(third,zero)["Result"]["Exit"]==0
    finally:
        env.pop("AUTODEV_CONFIG_FILE")

    # Managed starts require independent choices, even with only one override.
    env["AUTODEV_ROLE"]="proxy"
    try:
        assert cli("agent","models",session=first)==[
            {"model":"general","description":"Everyday coding","efforts":["low","medium"]},
            {"model":"strong","description":"Complex tasks","efforts":["high"]}]
        for args in [("worker","--task","feature"),
                     ("reviewer","--head","HEAD","--base","HEAD","--effort","high")]:
            error=invoke("agent","start",*args,"--prompt","test",session=first,ok=False)
            assert "--model" in error and "--effort" in error,error
        worker=start(first,"feature","INCORRECT","--model","general","--effort","medium")
        implementation=wait(first,worker)
        assert implementation["Result"]["Turn"]=="turn.completed"
        assert implementation["Args"][implementation["Args"].index("-m")+1]=="general"
        assert 'model_reasoning_effort="medium"' in implementation["Args"]
        error=invoke("agent","start","reviewer","--for",worker,"--model","strong",
                     "--prompt","review",session=first,ok=False)
        assert "--effort" in error,error
        bad=cli("agent","start","reviewer","--for",worker,"--model","strong","--effort","high",
                "--prompt","KNOWN_DEFECT",session=first)["id"]
        review=wait(first,bad)
        assert review["Result"]["Review"]["Verdict"]=="CHANGES_REQUIRED"
        assert review["Args"][review["Args"].index("-m")+1]=="strong"
        assert 'model_reasoning_effort="high"' in review["Args"]
        assert "unresolved" in invoke("git","integrate","--from",worker,"--reason","attempt",session=first,ok=False)
        same_head=cli("agent","resume",bad,"--prompt","second opinion",session=first)["id"]
        repeated=wait(first,same_head)
        assert repeated["Result"]["Review"]["Verdict"]=="PASS"
        assert (repeated["Model"],repeated["Effort"])==("strong","high")
    finally:
        env.pop("AUTODEV_ROLE")
    assert bad in invoke("git","integrate","--from",worker,"--review",same_head,session=first,ok=False)
    fixed=cli("agent","resume",worker,"--fix","--prompt","CORRECT",session=first)["id"]
    observed=wait(first,fixed)
    assert observed["Round"]==1 and observed["Resume"]==observed["Result"]["Thread"]
    def recorded_prompt(run):
        return json.loads((sessions/first/"runs"/run/"run.json").read_text())["Prompt"]
    resume_prompt=recorded_prompt(fixed)
    assert "INCORRECT" not in resume_prompt and "Defect repair round: 1" in resume_prompt
    assert "Original task record:" in resume_prompt and "CORRECT" in resume_prompt
    assert "Current worktree HEAD: "+wait(first,worker)["Result"]["Head"] in resume_prompt
    assert "CORRECTED_WORKER_RUN" in invoke("agent","resume",bad,"--head","HEAD","--prompt","ambiguous",session=first,ok=False)
    challenged=cli("agent","resume",bad,"--for",fixed,"--prompt","BROKEN_REPORT",session=first)["id"]
    invalid=wait(first,challenged)
    assert not invalid["Result"]["Review"] and "unavailable" in invalid["Result"]["Issue"]
    assert challenged in invoke("git","integrate","--from",fixed,"--reason","before retry",session=first,ok=False)
    assert "INCORRECT" in recorded_prompt(bad) and "INCORRECT" not in recorded_prompt(challenged)
    assert "git diff "+wait(first,bad)["Head"]+" "+invalid["Head"] in recorded_prompt(challenged)
    good=cli("agent","resume",challenged,"--for",fixed,"--prompt","verify correct",session=first)["id"]
    observed_review=wait(first,good)
    assert observed_review["Result"]["Review"]["Verdict"]=="PASS"
    commit=observed_review["Head"]
    summaries=cli("agent","status",session=first)
    review=next(state for state in summaries if state["Role"]=="reviewer")
    assert review=={"ID":good,"Role":"reviewer","Task":"feature","Status":"finished","Head":commit,
                    "Verdict":"PASS","Exit":0,"Logs":str(sessions/first/"runs"/good)}
    assert all(state["ID"] not in {bad,same_head,challenged} for state in summaries)
    assert cli("agent","result",bad,session=first)["execution"]["Result"]["Review"]["Findings"]
    assert bad in {state["ID"] for state in cli("status",first)["executions"]}
    preview=cli("preview","start","--source","--",sys.executable,"-c","import time; time.sleep(18)",session=first)["id"]
    assert "resource_busy" in invoke("git","integrate","--from",fixed,"--review",good,session=first,ok=False)
    cli("preview","stop",preview,session=first)
    assert preview_wait(first,preview)["Result"]["Stopped"]
    integrated=cli("git","integrate","--from",fixed,"--review",good,session=first)["integrated"]
    assert (tree/"feature.txt").read_text()=="CORRECT\n"
    dependent=start(first,"dependent","USES_PREVIOUS")
    assert wait(first,dependent)["Base"]==integrated
    independent=start(second,"other","UNCHANGED_BRANCH")
    assert wait(second,independent)["Base"]==git("rev-parse","HEAD")
    preview=cli("preview","start","--artifact","--",sys.executable,"-c","import time; print('ready', flush=True); time.sleep(18)",session=first)["id"]
    cli("git","integrate","--from",dependent,"--reason","fixture verified",session=first)
    assert cli("preview","status",preview,session=first)["execution"]["Head"]==integrated
    (tree/"preview-draft").write_text("untracked preflight failure")
    error=invoke("preview","restart",preview,session=first,ok=False)
    assert "uncommitted" in error
    assert cli("preview","status",preview,session=first)["execution"]["Status"]=="running"
    (tree/"preview-draft").unlink()
    bad_candidate=cli("preview","start","--artifact","--",sys.executable,"-c","raise SystemExit(42)",session=first)["id"]
    assert preview_wait(first,bad_candidate)["Result"]["Exit"]==42
    assert cli("preview","status",preview,session=first)["execution"]["Status"]=="running"
    cli("preview","stop",preview,session=first)
    preview_wait(first,preview)
    assert cli("clean","--apply",first)
    assert not (sessions/first/"trees/feature").exists() and (sessions/second/"trees/other").exists()

    # Force cleanup discards local files while preserving Git refs and history.
    cleanup=new()
    unfinished=start(cleanup,"unfinished","UNINTEGRATED")
    finished=wait(cleanup,unfinished)
    draft=Path(finished["Tree"])
    branch=f"refs/heads/autodev/{cleanup}/unfinished"
    git("config","core.excludesFile",str(root/"excludes"))
    (root/"excludes").write_text("build-cache/\n")
    (draft/"build-cache").mkdir()
    (draft/"build-cache/cache").write_text("ignored build output")
    (draft/"local-note").write_text("untracked")
    (draft/"README").write_text("tracked change")
    (draft/"user-link").symlink_to(repo/"untracked")
    assert "build-cache/cache" in git("ls-files","--others","--ignored","--exclude-standard",cwd=draft)
    assert cli("clean","--apply",cleanup)[0]["Outcome"]=="retained"
    assert cli("forceclean",cleanup,cwd=draft)[0]["Outcome"]=="retained"

    foreign=sessions/cleanup/"trees/foreign"
    git("worktree","add","-b","foreign",str(foreign),"HEAD")
    (foreign/"draft").write_text("outside managed branch")
    git("worktree","lock",str(draft))
    running=start(cleanup,"active","HOLD")
    try:
        retained={entry["Task"]: entry for entry in cli("forceclean",cleanup)}
        assert retained["active"]["Outcome"]=="retained" and "in use" in retained["active"]["Reason"]
        assert retained["unfinished"]["Outcome"]=="retained" and "locked" in retained["unfinished"]["Reason"]
        assert retained["foreign"]["Outcome"]=="retained" and (foreign/"draft").exists()
        assert cli("agent","status",running,session=cleanup)["execution"]["Status"] in {"starting","running"}
    finally:
        cli("agent","stop",running,session=cleanup)
        assert wait(cleanup,running)["Result"]["Stopped"]

    git("worktree","unlock",str(draft))
    state=(sessions/cleanup/"state.json").read_bytes()
    assert {entry["Task"] for entry in cli("forceclean",session=cleanup) if entry["Outcome"]=="removed"}=={"active","unfinished"}
    assert not draft.exists() and draft.as_posix() not in git("worktree","list","--porcelain")
    assert git("rev-parse",branch)==finished["Result"]["Head"]
    assert (sessions/cleanup/"state.json").read_bytes()==state
    assert wait(cleanup,unfinished)==finished
    assert [entry["Task"] for entry in cli("forceclean",cleanup)]==["foreign"]
    git("worktree","remove","--force",str(foreign))
    assert not cli("forceclean",cleanup)
    assert (sessions/second/"trees/other").exists()
    assert (repo/"README").read_text()=="user draft\n" and (repo/"untracked").read_text()=="user asset\n"

    # Exercise a real Git merge conflict without rolling back either version.
    one=start(second,"one","CONFLICT_A")
    two=start(second,"two","CONFLICT_B")
    wait(second,one)
    wait(second,two)
    cli("git","integrate","--from",one,"--reason","fixture",session=second)
    assert "resolve the native Git state" in invoke("git","integrate","--from",two,"--reason","fixture",session=second,ok=False)
    second_tree=sessions/second/"integration"
    assert git("status","--porcelain",cwd=second_tree).startswith("AA")
    assert (sessions/second/"trees/two/shared.txt").read_text()=="CONFLICT_B\n"

    # Attach a sibling repository while the existing Proxy is still alive.
    other = root/"other"
    git("clone", "--quiet", str(repo), str(other))
    main_base = git("rev-parse", "HEAD")
    (other/"README").write_text("second repository draft\n")
    (other/"asset").write_text("second repository asset\n")
    sentinel = root/"release-proxy"
    with subprocess.Popen([str(binary), "resume", first], cwd=repo,
                          env=dict(env, AUTODEV_TEST_PROXY_EXIT=str(sentinel)),
                          stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True) as proxy:
        try:
            for _ in range(100):
                if cli("status", first)["proxy_status"] == "active":
                    break
                time.sleep(.05)
            assert cli("status", first)["proxy_status"] == "active"
            # Simulate worktree creation interrupted after saving the baseline
            # and registering the target with Git.
            repo_id = hashlib.sha256(os.fsencode(other/".git")).hexdigest()[:32]
            pending = sessions/first/"repos"/repo_id
            pending.mkdir(parents=True)
            (pending/"unrelated").write_text("retain")
            invoke("repo", "add", str(other), session=first, ok=False)
            assert (pending/"unrelated").read_text() == "retain"
            (pending/"unrelated").unlink()
            branch = f"autodev/{first}/integration"
            git("worktree", "add", "-b", branch, str(pending), main_base, cwd=other)
            pending.rename(root/"interrupted-checkout")
            git("switch", "-c", "alternate", cwd=other)
            git("commit", "--allow-empty", "-m", "new source tip", cwd=other)
            attached = cli("repo", "add", str(other), session=first)
            assert attached["Project"]["Branch"] == "main" and attached["Project"]["Base"] == main_base
            git("switch", "main", cwd=other)
            checkout = Path(attached["Integration"])
            assert repo_id == attached["ID"]
            assert checkout != tree and attached["Head"] == main_base
            assert cli("repo", "add", str(checkout), session=first) == attached
            git("switch", "--detach", cwd=checkout)
            invoke("repo", "add", str(other), session=first, ok=False)
            assert git("rev-parse", "HEAD", cwd=checkout) == main_base
            git("switch", branch, cwd=checkout)
            assert cli("repo", "add", str(repo), session=first)["ID"] == "primary"
            assert cli("repo", "list", session=second)[0]["ID"] == "primary"
            assert len(cli("repo", "list", session=second)) == 1
            # Git can publish the linked tree and branch before writing the index.
            partial = root/"partial"
            git("clone", "--quiet", str(repo), str(partial))
            partial_id = hashlib.sha256(os.fsencode(partial/".git")).hexdigest()[:32]
            incomplete = sessions/first/"repos"/partial_id
            incomplete.mkdir()
            (incomplete/"guard").touch()
            invoke("repo", "add", str(partial), session=first, ok=False)
            (incomplete/"guard").unlink()
            git("worktree", "add", "--no-checkout", "-b", branch, str(incomplete), main_base, cwd=partial)
            entry = next(entry for entry in cli("repo", "list", session=first) if entry["ID"] == partial_id)
            assert "incomplete" in entry["Issue"]
            (incomplete/"README").write_text("preserve existing checkout data\n")
            invoke("repo", "add", str(partial), session=first, ok=False)
            assert (incomplete/"README").read_text() == "preserve existing checkout data\n"
            with (partial/".git/info/exclude").open("a") as exclude:
                exclude.write("\nREADME\n")
            assert git("check-ignore", "README", cwd=incomplete) == "README"
            invoke("repo", "add", str(partial), session=first, ok=False)
            assert (incomplete/"README").read_text() == "preserve existing checkout data\n"
            (incomplete/"README").rename(root/"preserved-checkout-data")
            recovered_checkout = cli("repo", "add", str(partial), session=first)
            assert recovered_checkout["Head"] == main_base
            assert (incomplete/"README").read_text() == "base\n"
            assert git("status", "--porcelain", cwd=incomplete) == ""
            assert proxy.poll() is None
        finally:
            sentinel.touch()
        proxy.communicate(timeout=15)
        assert proxy.returncode == 0

    # Even the current directory and a shared Git object cannot select a repository.
    ambiguous = [
        ("agent", "start", "worker", "--task", "ambiguous", "--prompt", "WORKS"),
        ("agent", "start", "reviewer", "--head", "HEAD", "--base", "HEAD", "--prompt", "review"),
        ("agent", "start", "reviewer", "--task", "unknown", "--head", "HEAD", "--base", "HEAD",
         "--prompt", "review"),
        ("preview", "start", "--", "true"),
        ("session", "record", "--kind", "disposition", "--commit", main_base, "--text", "ambiguous"),
        ("session", "record", "--kind", "disposition", "--task", "unknown",
         "--commit", main_base, "--text", "ambiguous"),
    ]
    for args in ambiguous:
        assert "specify --repo" in invoke(*args, cwd=checkout, session=first, ok=False)
    assert not (sessions/first/"tasks/ambiguous.json").exists()
    primary = cli("preview", "start", "--repo", "primary", "--", "true", session=first)
    assert preview_wait(first, primary["id"])["Tree"] == str(tree)
    cli("session", "record", "--kind", "requirement", "--text", "Session-wide note", session=first)
    cli("session", "record", "--kind", "disposition", "--repo", "primary", "--commit", "HEAD",
        "--text", "Explicit repository", session=first)

    # Both repositories initially share the same Git objects. Routing must
    # follow task ownership even when the wrong repository also has the base.
    invoke("agent", "start", "worker", "--task", "wrong-base", "--repo", repo_id,
           "--base", "missing", "--prompt", "bad base", session=first, ok=False)
    assert not (sessions/first/"tasks/wrong-base.json").exists()
    remote_worker = start(first, "attached", "INCORRECT", "--repo", str(other))
    remote_status = wait(first, remote_worker)
    assert remote_status["Repo"] == repo_id and remote_status["Base"] == main_base
    invoke("agent", "start", "worker", "--task", "attached", "--repo", "primary",
           "--prompt", "invalid reassignment", session=first, ok=False)
    invoke("agent", "start", "reviewer", "--for", remote_worker, "--repo", "primary",
           "--prompt", "invalid scope", session=first, ok=False)
    invoke("agent", "start", "reviewer", "--task", "attached", "--repo", "primary",
           "--head", "HEAD", "--base", "HEAD", "--prompt", "wrong task scope", session=first, ok=False)
    rejected = cli("agent", "start", "reviewer", "--for", remote_worker,
                   "--prompt", "KNOWN_DEFECT", session=first)["id"]
    assert wait(first, rejected)["Result"]["Review"]["Verdict"] == "CHANGES_REQUIRED"
    invoke("agent", "resume", rejected, "--for", fixed, "--prompt", "different repository",
           session=first, ok=False)
    repaired = cli("agent", "resume", remote_worker, "--fix", "--prompt", "CORRECT",
                   session=first)["id"]
    assert wait(first, repaired)["Round"] == 1
    assert cli("agent", "capture", repaired, session=first)["captured"] == wait(first, repaired)["Result"]["Head"]
    revised = cli("agent", "resume", rejected, "--for", repaired, "--prompt", "verify repair",
                  session=first)["id"]
    assert wait(first, revised)["Result"]["Review"]["Verdict"] == "PASS"
    invoke("git", "integrate", "--from", repaired, "--review", good, session=first, ok=False)
    assert not (checkout/"attached.txt").exists()
    combined = cli("git", "integrate", "--from", repaired, "--review", revised,
                   session=first)["integrated"]
    assert (checkout/"attached.txt").read_text() == "CORRECT\n"
    assert not (tree/"attached.txt").exists()
    assert cli("repo", "add", str(other), session=first)["Head"] == combined
    cli("session", "record", "--kind", "disposition", "--run", revised, "--commit", combined,
        "--text", "Verified scope", session=first)
    invoke("session", "record", "--kind", "disposition", "--run", revised, "--repo", "primary",
           "--commit", combined, "--text", "Wrong scope", session=first, ok=False)
    cli("session", "record", "--kind", "disposition", "--task", "attached", "--commit", "HEAD",
        "--text", "Inferred task repository", session=first)
    standalone = cli("agent", "start", "reviewer", "--base", main_base, "--head", combined,
                     "--task", "attached", "--prompt", "Review integration", session=first)["id"]
    observed = wait(first, standalone)
    assert observed["Tree"] == str(checkout) and observed["Result"]["Review"]["Verdict"] == "PASS"
    assert any(n["Text"] == "Inferred task repository" and n["Commit"] == combined and n["Repo"] == repo_id
               for n in cli("status", first)["notes"])
    candidate = cli("preview", "start", "--repo", repo_id, "--", sys.executable, "-c",
                    "from pathlib import Path; assert Path('attached.txt').is_file()", session=first)
    assert candidate["commit"] == combined and preview_wait(first, candidate["id"])["Result"]["Exit"] == 0
    restarted = cli("preview", "restart", candidate["id"], session=first)
    assert preview_wait(first, restarted["id"])["Tree"] == str(checkout)
    assert [n for n in cli("status", first)["notes"] if n.get("Run") == revised and
            n["Kind"] == "disposition"][0]["Repo"] == repo_id
    assert cli("usage", first, "--json")
    assert any(item.get("Repo") == repo_id for item in cli("agent", "status", session=first))
    cli("clean", "--apply", first)
    assert not (sessions/first/"trees/attached").exists() and checkout.exists()

    draft_run = start(first, "attached-draft", "NO_COMMIT", "--repo", repo_id)
    draft_tree = Path(wait(first, draft_run)["Tree"])
    draft_result=sessions/first/"runs"/draft_run/"result.json"
    saved_draft_result=draft_result.read_bytes()
    for lose_result in (False,True):
        if lose_result:
            draft_result.unlink()
        for operation in [("start","worker","--task","attached-draft"),("resume",draft_run)]:
            assert "--fix or --remedy" in invoke("agent",*operation,"--prompt","change draft approach",
                                                 session=first,ok=False)
    draft_result.write_bytes(saved_draft_result)
    replacement = wait(first, start(first, "attached-draft", "NO_COMMIT"))
    assert replacement["Repo"] == repo_id and replacement["Tree"] == str(draft_tree)
    assert (draft_tree/"attached-draft.txt").exists()
    nested_source = draft_tree/"nested-repository"
    git("clone", "--quiet", str(repo), str(nested_source))
    def force_draft():
        return next(item for item in cli("forceclean", first) if item["Task"] == "attached-draft")
    assert force_draft()["Reason"] == "worktree contains a nested Git repository"
    cli("repo", "add", str(nested_source), session=first)
    assert force_draft()["Reason"] == "worktree contains the current directory or original repository"
    assert (nested_source/"README").exists() and (draft_tree/"attached-draft.txt").exists()
    draft2 = start(first, "attached-disposable", "NO_COMMIT", "--repo", repo_id)
    disposable = Path(wait(first, draft2)["Tree"])
    assert any(item["Task"] == "attached-disposable" and item["Outcome"] == "removed"
               for item in cli("forceclean", first))
    assert not disposable.exists() and (other/"asset").exists()

    # A plain Proxy keeps its original directory and native binding after attachment.
    parent = root/"plain"
    parent.mkdir()
    empty = parent/"empty"
    empty.mkdir()
    empty_id = new(empty)
    assert cli("repo", "list", cwd=empty) == []
    env["AUTODEV_TEST_START_DIR"] = str(empty)
    invoke("resume", cwd=empty)
    env.pop("AUTODEV_TEST_START_DIR")
    invoke("resume", empty_id, cwd=root)
    (parent/"user-file").write_text("keep me")
    for name in ("alpha", "beta"):
        source = parent/name
        source.mkdir()
        git("init", "-b", "main", cwd=source)
        git("commit", "--allow-empty", "-m", "base", cwd=source)
    plain = new(parent)
    plain_status = cli("status", plain)
    plain_tree = Path(plain_status["integration"])
    assert plain_status["session"]["StartDir"] == str(parent)
    assert plain_status["repositories"] == [] and not plain_status["git_issue"]
    assert not (plain_tree/".git").exists()
    assert cli("session", "record", "--kind", "requirement", "--text", "plain request", cwd=parent)
    assert "no primary repository" in invoke("agent", "start", "worker", "--task", "missing",
                                              "--prompt", "WORKS", cwd=parent, ok=False)
    assert "no primary repository" in invoke("preview", "start", "--", "true", cwd=parent, ok=False)
    assert "no primary repository" in invoke("relocate", plain, str(parent/"alpha"), ok=False)
    assert not list((sessions/plain/"trees").iterdir())
    alpha = cli("repo", "add", "alpha", cwd=parent)
    assert "specify --repo" in invoke("preview", "start", "--", "true", cwd=parent, ok=False)
    beta = cli("repo", "add", "beta", cwd=parent)
    assert {x["ID"] for x in cli("repo", "list", cwd=parent/"beta")} == {alpha["ID"], beta["ID"]}
    assert "no primary repository" in invoke("preview", "start", "--repo", "primary",
                                              "--", "true", cwd=parent, ok=False)
    result = start(plain, "plain-task", "WORKS", "--repo", alpha["ID"])
    assert wait(plain, result)["Repo"] == alpha["ID"]
    review = cli("agent", "start", "reviewer", "--for", result, "--prompt", "PASS", cwd=parent)["id"]
    assert wait(plain, review)["Repo"] == alpha["ID"]
    cli("git", "integrate", "--from", result, "--review", review, cwd=parent)
    assert cli("clean", "--apply", plain)[0]["Outcome"] == "removed"
    draft = start(plain, "plain-draft", "NO_COMMIT", "--repo", beta["ID"])
    assert wait(plain, draft)["Repo"] == beta["ID"]
    assert cli("forceclean", plain)[0]["Outcome"] == "removed"
    assert cli("usage", "--json", cwd=parent)["session_id"] == plain
    invoke("resume", plain, cwd=parent/"alpha")
    assert cli("status", plain)["integration"] == str(plain_tree)
    assert not (plain_tree/".git").exists() and (parent/"user-file").read_text() == "keep me"
    for name in ("alpha", "beta"):
        assert git("status", "--porcelain", cwd=parent/name) == ""
    unborn = parent/"unborn"
    git("init", str(unborn), cwd=parent)
    assert "initial commit" in invoke(str(unborn), cwd=parent, ok=False)
    corrupt = parent/"alpha"/"corrupt"
    (corrupt/".git").mkdir(parents=True)
    assert "could not discover" in invoke(str(corrupt), cwd=parent, ok=False)
    unreadable = parent/"unreadable"
    unreadable.mkdir(mode=0o000)
    try:
        if not windows and os.geteuid() != 0:
            assert "permission denied" in invoke(str(unreadable), cwd=parent, ok=False).lower()
    finally:
        unreadable.chmod(0o700)
    git("init", "-b", "main", cwd=empty)
    git("commit", "--allow-empty", "-m", "reuse launch directory", cwd=empty)
    assert empty_id not in invoke("status", cwd=empty)
    invoke(str(parent/"absent"), cwd=parent, ok=False)
    invoke(str(parent/"user-file"), cwd=parent, ok=False)
    no_git = subprocess.run([str(binary), str(empty)], cwd=parent, env=dict(env, PATH=str(bin_dir)),
                            capture_output=True, text=True, timeout=25)
    assert no_git.returncode != 0 and "executable file not found" in no_git.stderr

    # Corrupt a record, leave the conflicted session intact, and start again.
    (sessions/first/"state.json").write_text("{")
    invoke("resume",first)
    assert any(entry["ID"] == repo_id and entry["Head"] == combined
               for entry in cli("repo", "list", session=first))
    invoke("agent", "start", "worker", "--task", "attached", "--repo", "primary",
           "--prompt", "still bound", session=first, ok=False)
    assert new() not in {first,second}
    invoke("stop","--cancel",first)
    assert cli("status",first)["session"]["Intent"]=="cancel"
    invoke("agent","start","worker","--task","no-restart","--prompt","WORKS",session=first,ok=False)
    assert (repo/"untracked").read_text()=="user asset\n"
    moved = root/"moved"
    repo.rename(moved)
    invoke("relocate",first,str(moved),cwd=moved)
    assert cli("status",first,cwd=moved)["session"]["Project"]["Path"]==str(moved)
    assert first in invoke("status", cwd=moved)
    (repo/"nested").mkdir(parents=True)
    assert first not in invoke("status", cwd=repo/"nested")
    env["AUTODEV_TEST_START_DIR"] = "absent"
    invoke("resume", first, cwd=moved)
    env.pop("AUTODEV_TEST_START_DIR")
    assert git("rev-parse","--show-toplevel",cwd=tree)==tree.as_posix()
    assert any(entry["ID"] == repo_id and entry["Head"] == combined
               for entry in cli("repo", "list", cwd=moved, session=first))
    assert (other/"README").read_text() == "second repository draft\n"
    assert (other/"asset").read_text() == "second repository asset\n"
    assert git("rev-parse", "HEAD", cwd=other) == main_base
print("AutoDev smoke passed (mock Codex, real Git and native processes)")

subprocess.run([sys.executable, Path(__file__).with_name("remote_smoke.py"), binary], check=True)
