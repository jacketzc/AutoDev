#!/usr/bin/env python3
"""Run with python3 tests/smoke.py ./dist/autodev."""
import concurrent.futures
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

binary = Path(sys.argv[1]).resolve()
with tempfile.TemporaryDirectory(prefix="autodev-smoke-") as temp:
    root = Path(temp)
    repo = root / "repo"
    repo.mkdir()
    bin_dir = root / "bin"
    bin_dir.mkdir()
    shutil.copy2(Path(__file__).with_name("fake-codex.py"), bin_dir / "codex")
    trace = root / "proxy-trace"
    env = dict(os.environ, PATH=str(bin_dir)+":"+os.environ["PATH"],
               XDG_DATA_HOME=str(root/"data"), XDG_CONFIG_HOME=str(root/"config"),
               AUTODEV_TEST_TRACE=str(trace), GIT_AUTHOR_NAME="Fixture", GIT_AUTHOR_EMAIL="fixture@example.invalid",
               GIT_COMMITTER_NAME="Fixture", GIT_COMMITTER_EMAIL="fixture@example.invalid")
    for key in ["AUTODEV_SESSION","AUTODEV_ROLE","AUTODEV_CONFIG_FILE"]:
        env.pop(key,None)
    sessions = root/"data/autodev/sessions"
    def invoke(*args,cwd=repo,session=None,ok=True,program=str(binary)):
        local = env.copy()
        if session:
            local["AUTODEV_SESSION"] = session
        process = subprocess.run([program,*args],cwd=cwd,env=local,text=True,capture_output=True,timeout=25)
        assert (process.returncode==0)==ok,(args,process.returncode,process.stdout,process.stderr)
        return process.stdout.strip()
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
        return cli("agent","wait","--timeout","9s",run,session=session)[0]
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
        assert resumed.stdout == native_output, resumed.stdout
        assert resumed.stderr == resume_hint + error, resumed.stderr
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
        fault=start(third,"runtime-error","FAIL_RUNTIME")
        failed=wait(third,fault)["Result"]
        assert failed["Exit"]==4 and failed["Turn"]=="turn.failed"
        follow=start(third,"runtime-recovered","WORKS")
        assert wait(third,follow)["Result"]["Exit"]==0
    finally:
        for session,hold in reviewing:
            cli("agent","stop",hold,session=session)
            assert wait(session,hold)["Result"]["Stopped"]

    incomplete=start(third,"incomplete","MISSING_TERMINAL","--model","fixture-model","--effort","low")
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
    retry=cli("agent","resume",incomplete,"--effort","high","--prompt","RECOVERED_HOLD",session=third)["id"]
    try:
        listing=cli("agent","status",session=third)
        assert listing[0]["ID"]==retry and listing[0]["Status"] in {"starting","running"}
        assert "Model" not in listing[0] and "Args" not in listing[0]
        duplicate=invoke("agent","resume",incomplete,"--prompt","duplicate",session=third,ok=False)
        assert "resource_busy" in duplicate
    finally:
        cli("agent","stop",retry,session=third)
        stopped=wait(third,retry)
    assert stopped["Result"]["Stopped"] and stopped["Round"]==0
    assert stopped["Resume"]==missing["Recovery"]["NativeID"]
    assert stopped["Model"]=="fixture-model" and stopped["Effort"]=="high"

    handoff=start(third,"handoff","NO_COMMIT")
    dirty=wait(third,handoff)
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

    worker=start(first,"feature","INCORRECT")
    assert wait(first,worker)["Result"]["Turn"]=="turn.completed"
    bad=cli("agent","start","reviewer","--for",worker,"--prompt","KNOWN_DEFECT",session=first)["id"]
    assert wait(first,bad)["Result"]["Review"]["Verdict"]=="CHANGES_REQUIRED"
    assert "unresolved" in invoke("git","integrate","--from",worker,"--reason","attempt",session=first,ok=False)
    same_head=cli("agent","resume",bad,"--prompt","second opinion",session=first)["id"]
    assert wait(first,same_head)["Result"]["Review"]["Verdict"]=="PASS"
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
    preview=cli("preview","start","--source","--","sleep","18",session=first)["id"]
    assert "resource_busy" in invoke("git","integrate","--from",fixed,"--review",good,session=first,ok=False)
    cli("preview","stop",preview,session=first)
    assert preview_wait(first,preview)["Result"]["Stopped"]
    integrated=cli("git","integrate","--from",fixed,"--review",good,session=first)["integrated"]
    assert (tree/"feature.txt").read_text()=="CORRECT\n"
    dependent=start(first,"dependent","USES_PREVIOUS")
    assert wait(first,dependent)["Base"]==integrated
    independent=start(second,"other","UNCHANGED_BRANCH")
    assert wait(second,independent)["Base"]==git("rev-parse","HEAD")
    preview=cli("preview","start","--artifact","--","sh","-c","printf ready; sleep 18",session=first)["id"]
    cli("git","integrate","--from",dependent,"--reason","fixture verified",session=first)
    assert cli("preview","status",preview,session=first)["execution"]["Head"]==integrated
    (tree/"preview-draft").write_text("untracked preflight failure")
    error=invoke("preview","restart",preview,session=first,ok=False)
    assert "uncommitted" in error
    assert cli("preview","status",preview,session=first)["execution"]["Status"]=="running"
    (tree/"preview-draft").unlink()
    bad_candidate=cli("preview","start","--artifact","--","sh","-c","exit 42",session=first)["id"]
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
    assert not draft.exists() and str(draft) not in git("worktree","list","--porcelain")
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

    # Corrupt a record, leave the conflicted session intact, and start again.
    (sessions/first/"state.json").write_text("{")
    invoke("resume",first)
    assert new() not in {first,second}
    invoke("stop","--cancel",first)
    assert cli("status",first)["session"]["Intent"]=="cancel"
    invoke("agent","start","worker","--task","no-restart","--prompt","WORKS",session=first,ok=False)
    assert (repo/"untracked").read_text()=="user asset\n"
    moved = root/"moved"
    repo.rename(moved)
    invoke("relocate",first,str(moved),cwd=moved)
    assert cli("status",first,cwd=moved)["session"]["Project"]["Path"]==str(moved)
    assert git("rev-parse","--show-toplevel",cwd=tree)==str(tree)
print("AutoDev smoke passed (mock Codex, real Git and Linux processes)")
