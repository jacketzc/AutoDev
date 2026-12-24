"""Run two isolated AutoDev homes over a fake system ssh, with real Git and Runners."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time


def test_remote(binary):
    windows = os.name == "nt"
    with tempfile.TemporaryDirectory(prefix="autodev-remote-") as temp:
        root = Path(temp).resolve()
        tools = root/"bin"
        tools.mkdir()
        env = dict(os.environ, TEST_BINARY=str(binary), TEST_PEERS=str(root),
                   PATH=str(tools)+os.pathsep+os.environ["PATH"],
                   AUTODEV_TEST_TRACE=str(root/"trace"), AUTODEV_TEST_PYTHON=sys.executable,
                   AUTODEV_TEST_SCRIPT=str(Path(__file__).with_name("fake-codex.py").resolve()),
                   GIT_AUTHOR_NAME="Test", GIT_AUTHOR_EMAIL="test@example.invalid",
                   GIT_COMMITTER_NAME="Test", GIT_COMMITTER_EMAIL="test@example.invalid")
        for key in ["AUTODEV_ROLE","AUTODEV_SESSION","AUTODEV_CONFIG_FILE"]:
            env.pop(key, None)
        if windows:
            subprocess.run(["go","build","-o",tools/"codex.exe",Path(__file__).with_name("fake_windows.go")],check=True)
            shutil.copy2(tools/"codex.exe",tools/"ssh.exe")
        else:
            for name in ["ssh","codex"]:
                shutil.copy2(Path(__file__).with_name(f"fake-{name}.py"),tools/name)
        for side in ["left","right"]:
            home = root/side
            repo = home/"repos"/"repo & test"
            repo.mkdir(parents=True)
            def git(*args):
                return subprocess.check_output(["git",*args],cwd=repo,env=env,text=True).strip()
            if side == "left":
                git("init","-b","main")
                git("commit","--allow-empty","-m","base")
                base = git("rev-parse","HEAD")
                git("remote","add","origin","https://user:secret@example.invalid/org/repo.git")
            else:
                shutil.copytree(root/"left"/"repos"/repo.name,repo,dirs_exist_ok=True)
                git("remote","set-url","origin","git@example.invalid:org/repo.git")
            (home/"config"/"autodev").mkdir(parents=True)
            (home/"config"/"autodev"/"config.toml").write_text('default_agent="codex"\n')
        for side,peer in [("left","right"),("right","left")]:
            home,other = root/side,root/peer
            repo = home/"repos"/"repo & test"
            env.update(XDG_DATA_HOME=str(home/"data"),XDG_CONFIG_HOME=str(home/"config"),
                       LOCALAPPDATA=str(home/"data"),APPDATA=str(home/"config"))
            env.pop("AUTODEV_SESSION",None)
            def invoke(*args,ok=True):
                p = subprocess.run([binary,*args],env=env,cwd=repo,capture_output=True,text=True,timeout=25)
                assert (p.returncode==0)==ok,(args,p.stdout,p.stderr)
                return json.loads(p.stdout) if p.stdout.startswith(("{","[")) else p.stderr
            def remote(*args,**kw):
                return invoke("remote",*args,**kw)
            remote("add","-oProxyCommand=x",ok=False)
            remote("add",peer)
            assert peer in remote("list")
            assert "disabled" in remote("check",peer,ok=False)
            policy = other/"config"/"autodev"/"receiver.json"
            policy.write_text(json.dumps({"Enabled":True,"Roots":[str(other/"repos")]}))
            assert remote("check",peer)["Probe"]["Codex"]
            sessions = home/"data"/"autodev"/"sessions"
            def new_session():
                before = set(sessions.glob("*"))
                invoke()
                session = (set(sessions.glob("*"))-before).pop().name
                env["AUTODEV_SESSION"] = session
                return session
            def observed(marker):
                deadline = time.monotonic() + 20
                while not marker.exists():
                    assert time.monotonic() < deadline, marker
                    time.sleep(.02)

            def advance_failure():
                session = new_session()
                tree = sessions/session/"integration"
                def run(path, *args):
                    return git("-C",str(path),*args)
                (tree/".gitignore").write_text("build/\n")
                run(tree,"add",".gitignore")
                run(tree,"commit","-qm","ignore artifacts")
                initial = run(tree,"rev-parse","HEAD")
                name = "advance"
                remote("submit",peer,name,initial,"TOOLS","--mode","develop")
                done = invoke("agent","wait","remote:"+name)[0]["Last"]
                assert done["Outcome"]=="done",done
                data = other/"data"/"autodev"
                received = data/"sessions"/done["Session"]
                integration, worker = received/"integration", received/"trees"/name
                baseline = received/"tasks"/(name+".base.json")
                receipt = next(p for p in (data/"received").iterdir()
                               if not p.suffix and json.loads(p.read_text())["Session"]==done["Session"])
                (tree/"build").mkdir()
                (tree/"build"/"sample.txt").write_text("tracked\n")
                run(tree,"add","-f","build/sample.txt")
                run(tree,"commit","-qm","track former output")
                target = run(tree,"rev-parse","HEAD")
                artifact = worker/"build"/"sample.txt"
                artifact.parent.mkdir()
                artifact.write_bytes(b"keep this build")
                repair = ("reply",name,"increment","TOOLS REPAIR","--mode","develop","--base",target)
                def snapshot():
                    refs = []
                    for path in (integration,worker):
                        assert not run(path,"status","--porcelain=v1","--untracked-files=all")
                        refs.append((run(path,"symbolic-ref","HEAD"),run(path,"rev-parse","HEAD")))
                    return (refs,baseline.read_bytes(),receipt.read_bytes(),
                            set((received/"runs").iterdir()),(other/"turns").read_bytes())
                original = snapshot()
                def rejected():
                    error = remote(*repair,ok=False)["error"]
                    after = snapshot()
                    assert original==after,(error,original[0],after[0])
                    assert remote("result",name)["last"]==done
                rejected()
                assert artifact.read_bytes()==b"keep this build"
                artifact.unlink()

                # Fail after the second checkout actually switched HEAD.
                hook = other/"repos"/repo.name/".git"/"hooks"/"post-checkout"
                hook.write_bytes(('#!/bin/sh\nif test "$2" = "'+target+'" && test "${PWD##*/}" = advance; then exit 1; fi\n').encode())
                hook.chmod(0o755)
                rejected()
                hook.unlink()
                remote(*repair)
                updated = invoke("agent","wait","remote:"+name)[0]["Last"]
                assert updated["Outcome"]=="done" and updated["Thread"]==done["Thread"],updated
                assert json.loads(baseline.read_text())==target
                assert remote(*repair)["last"]["Run"]==updated["Run"]
                assert (other/"turns").read_bytes().splitlines()==original[-1].splitlines()+[done["Thread"].encode()]
                env.pop("AUTODEV_SESSION")

            def local_verify_order():
                session = new_session()
                marker = root/"verify-started"
                command = ("git","verify","--",sys.executable,"-c",
                           "from pathlib import Path; import sys; Path(sys.argv[1]).touch()",str(marker))
                gate = root/"verify-gate"
                gate.mkdir()
                shutil.copy2(tools/("codex.exe" if windows else "codex"),
                             gate/("git.exe" if windows else "git"))
                gated = dict(env, TEST_GIT=shutil.which("git"), TEST_VERIFY_GATE=str(gate),
                             PATH=str(gate)+os.pathsep+env["PATH"])
                # Freeze verify after internalContext loaded the original active session.
                with subprocess.Popen([binary,*command],cwd=repo,env=gated,stdout=subprocess.PIPE,
                                      stderr=subprocess.PIPE,text=True) as pending:
                    observed(gate/"loaded")
                    invoke("stop",session)
                    (gate/"release").touch()
                    out,err = pending.communicate(timeout=20)
                if not pending.returncode:
                    invoke("agent","wait",json.loads(out)["id"])
                assert pending.returncode and "pause" in json.loads(out)["error"],(out,err,marker.exists())
                assert not marker.exists() and not any((sessions/session/"runs").iterdir())
                invoke("resume",session)
                hold = (*command[:5],command[5]+"; import time; time.sleep(30)",str(marker))
                run = invoke(*hold)["id"]
                observed(marker)
                invoke("stop",session)
                stopped = invoke("agent","wait","--timeout","12s",run)
                assert stopped[0]["Result"]["Stopped"],stopped
                marker.unlink()
                invoke("resume",session)
                run = invoke(*command)["id"]
                assert invoke("agent","wait",run)[0]["Result"]["Exit"]==0 and marker.exists()
                marker.unlink()
                env.pop("AUTODEV_SESSION")
                for intent in ("cancel","abandon","complete"):
                    session = new_session()
                    if intent=="complete":
                        invoke("session","record","--kind","complete","--text","done")
                    else:
                        invoke("stop","--"+intent,session)
                    assert intent in invoke(*command,ok=False)["error"]
                    assert not marker.exists() and not any((sessions/session/"runs").iterdir())
                    env.pop("AUTODEV_SESSION")

            def paused_products():
                session = new_session()
                marker = root/"checks"
                check = [sys.executable,"-c","import sys; open(sys.argv[1],'a').write('checked\\n')",str(marker)]
                policy.write_text(json.dumps({"Enabled":True,"Roots":[str(other/"repos")],
                    "Checks":{"example.invalid/org/repo":{"once":check}}}))
                def finish(name):
                    state = invoke("agent","wait","remote:"+name)[0]["Last"]
                    assert state["Outcome"]=="done",state
                    return state
                developed = {}
                for name in ("uncollected","collected"):
                    remote("submit",peer,name,base,"TOOLS","--mode","develop")
                    developed[name] = finish(name)
                collected = remote("collect","collected")
                proof = sessions/session/"delegations"/"collected"/("product-"+collected["Run"]+".json")
                saved = proof.read_bytes()
                remote("submit",peer,"verified",base,"test","--mode","verify","--check","once")
                verified = finish("verified")
                local = invoke("git","verify","--",*check)["id"]
                assert invoke("agent","wait",local)[0]["Result"]["Exit"]==0
                pid = other/"turns.pid"
                pid.unlink(missing_ok=True)
                remote("submit",peer,"ongoing",base,"HOLD")
                observed(pid)
                before = (other/"turns").read_bytes()
                paused = subprocess.run([binary,"stop",session],env=env,cwd=repo,
                                        capture_output=True,text=True,timeout=40)
                assert paused.returncode==0 or "pending confirmation" in paused.stderr,paused
                deadline = time.monotonic()+20
                while True:
                    stopped = remote("status","ongoing")
                    if not stopped["pending"]:
                        break
                    assert time.monotonic()<deadline,stopped
                    time.sleep(.1)
                assert stopped["last"]["Stopped"] and stopped["last"]["Status"]=="stopped"
                invoke("resume",session)
                for name in ("uncollected","collected","verified"):
                    state = remote("result",name)["last"]
                    assert state["Status"]=="finished" and state["Stopped"] and state["PauseID"]
                    assert state["Intent"]=="pause" and state["Outcome"]=="done"
                assert proof.read_bytes()==saved
                # Re-read actual receiver evidence even when the controller has a cached success.
                received = other/"data"/"autodev"/"sessions"
                run = received/verified["Session"]/"runs"/verified["Run"]/"result.json"
                original = run.read_bytes()
                run.write_text(json.dumps(dict(json.loads(original),Exit=1)))
                remote("confirm","verified",local,ok=False)
                run.write_bytes(original)
                confirmed = remote("confirm","verified",local)
                assert confirmed["remote"]["Run"]==verified["Run"]
                reused = [c for c in invoke("status",session)["report"]["Checks"] if c["Conclusion"]=="REUSED"]
                assert len(reused)==1 and base in reused[0]["Reason"]
                first = developed["uncollected"]
                report = received/first["Session"]/"runs"/first["Review"]["Run"]/"result.json"
                original = report.read_bytes()
                stale = json.loads(original)
                stale["Review"]["Verification"] = "changed evidence"
                report.write_text(json.dumps(stale))
                remote("collect","uncollected",ok=False)
                report.write_bytes(original)
                product = remote("collect","uncollected")
                assert product["Intent"]=="pause" and product["Review"]["Verdict"]=="PASS"
                integrate = ("git","integrate","--remote","collected")
                dirty = received/collected["Session"]/"integration"/"unexpected"
                dirty.touch()
                invoke(*integrate,ok=False)
                dirty.unlink()
                proof.write_text(json.dumps(dict(collected,Run="different")))
                invoke(*integrate,ok=False)
                proof.write_bytes(saved)
                remote("stop","verified","cancel")
                remote("confirm","verified",local,ok=False)
                remote("stop","uncollected","abandon")
                remote("collect","uncollected",ok=False)
                assert invoke(*integrate)["source"]==collected["Head"]
                def cleanup(*args):
                    return {i["Task"]:i for i in invoke("clean",*args,session)}
                key = "remote:collected"
                worker = received/collected["Session"]/"trees"/"collected"
                assert cleanup()[key]["Outcome"]=="retained"
                policy.write_text(json.dumps(dict(json.loads(policy.read_text()),CleanWorkers=True)))
                preview=cleanup()
                assert preview[key]["Outcome"]=="eligible" and worker.is_dir(),preview
                assert preview["remote:uncollected"]["Outcome"]=="retained"
                (worker/"draft").touch()
                assert cleanup("--apply")[key]["Outcome"]=="retained"
                (worker/"draft").unlink()
                (other/"offline").touch()
                assert cleanup("--apply")[key]["Outcome"]=="retained" and worker.exists()
                (other/"offline").unlink()
                assert cleanup("--apply")[key]["Outcome"]=="removed" and not worker.exists()
                assert (received/first["Session"]/"trees"/"uncollected").is_dir()
                assert (other/"turns").read_bytes()==before
                assert marker.read_text().splitlines()==["checked","checked"]
                assert remote("result","ongoing")["last"]["Status"]=="stopped"
                env.pop("AUTODEV_SESSION")

            session = new_session()
            task = "task-"+side
            def wait(status):
                for _ in range(150):
                    reply = remote("result",task)
                    state = reply["last"]
                    if state["Status"]==status and not reply["pending"]:
                        return state
                    if state["Status"]=="failed":
                        logs = other/"data"/"autodev"/"sessions"/state["Session"]/"runs"/state["Run"]
                        raise AssertionError((state,(logs/"stderr").read_text()))
                    time.sleep(.1)
                raise AssertionError(reply)
            text = "TOOLS $(exit 8) & 'test'"
            submit = ("submit",peer,task,base,text)
            (other/"lose").touch()
            assert remote(*submit)["connection"]=="online"
            assert (other/"actions").read_text().splitlines()[-2:]==["submit","status"]
            state = wait("finished")
            assert state["Head"]==base and state["Message"]=="verified "+text
            duplicate = remote(*submit)
            assert duplicate["last"]["Run"]==state["Run"] and duplicate["same_candidate"]
            run = other/"data"/"autodev"/"sessions"/state["Session"]/"runs"/state["Run"]
            # Simulate an interrupted runner with durable thread events but no final receipt.
            (run/"result.json").rename(run/"saved.json")
            assert remote(*submit)["last"]["Status"]=="interrupted"
            (run/"saved.json").rename(run/"result.json")
            tree = run.parent.parent/"integration"
            (tree/"changed").write_text("unverified")
            assert "Git state changed" in remote("status",task,ok=False)["error"]
            (tree/"changed").unlink()
            remote(*submit[:-1],"changed",ok=False)
            assert (other/"turns").read_text().splitlines()==[state["Thread"]]
            remote("reply",task,"again","HOLD")
            for _ in range(150):
                if (other/"turns.pid").exists():
                    break
                time.sleep(.1)
            assert (other/"turns.pid").exists()
            (other/"offline").touch()
            assert remote("status",task,ok=False)["connection"]=="offline"
            assert remote("stop",task,"pause",ok=False)["pending"]=="stop pause"
            (other/"offline").unlink()
            assert wait("stopped")["Intent"]=="pause"
            if not windows:
                child = Path("/proc")/(other/"turns.pid").read_text()/"stat"
                if child.exists():
                    assert child.read_text().split()[2]=="Z"
            (other/"lose").touch()
            assert remote("reply",task,"continue","resume",ok=False)["pending"]=="reply"
            assert not remote("status",task)["pending"]
            assert wait("finished")["Thread"]==state["Thread"]
            remote("reply",task,"continue","resume")
            assert (other/"turns").read_text().splitlines()==[state["Thread"]]*3
            remote("reply",task,"continue","different",ok=False)
            (other/"turns.pid").unlink()
            remote("reply",task,"cancel-test","HOLD")
            for _ in range(150):
                if (other/"turns.pid").exists():
                    break
                time.sleep(.1)
            assert (other/"turns.pid").exists()
            (other/"offline").touch()
            invoke("stop","--cancel",session,ok=False)
            (other/"offline").unlink()
            cached=invoke("status",session)["report"]["Nodes"][task]
            assert cached["Connection"]=="offline" and cached["Pending"]=="stop cancel"
            invoke("resume",session)
            assert wait("stopped")["Intent"]=="cancel"
            assert len((other/"turns").read_text().splitlines())==4
            env.pop("AUTODEV_SESSION")
            if side == "left":
                # Keep the original two-way smoke counts independent of the fault cases.
                (other/"turns.pid").unlink()
                session = new_session()

                def first(name, prompt="initial"):
                    nonlocal task
                    task = name
                    remote("submit",peer,task,base,prompt)

                def late_reply():
                    first("delayed")
                    done = wait("finished")
                    turns = (other/"turns").read_text()
                    (other/"intercept").touch()
                    assert remote("reply",task,"late","obsolete",ok=False)["connection"]=="offline"
                    assert remote("status",task)["pending"]=="reply"
                    invoke("resume",session)
                    assert invoke("status",session)["report"]["Nodes"][task]["Pending"]=="reply"
                    assert (other/"turns").read_text()==turns
                    pause = remote("stop",task,"pause")
                    assert not pause["pending"] and pause["last"]["Stopped"], pause
                    (other/"deliver").touch()
                    current = remote("status",task)["last"]
                    assert current["Run"]==done["Run"] and current.get("Intent")=="pause", current
                    assert json.loads((other/"delivered.json").read_bytes()).get("Error")
                    assert (other/"turns").read_text()==turns
                    # Even a reply issued after pause 1 must not resume pause 2.
                    (other/"intercept").touch()
                    remote("reply",task,"late2","obsolete",ok=False)
                    pause2 = remote("stop",task,"pause")
                    assert pause2["last"]["PauseID"]!=pause["last"]["PauseID"]
                    (other/"deliver").touch()
                    assert remote("status",task)["last"]["Run"]==done["Run"]
                    remote("reply",task,"new","continue")
                    assert wait("finished")["Thread"]==done["Thread"]
                    (other/"deliver").touch()
                    assert remote("status",task)["last"]["Message"]=="verified continue"
                    remote("stop",task,"abandon")
                    remote("reply",task,"forbidden","continue",ok=False)

                def before_launch(resume):
                    name = "early-resume" if resume else "early-first"
                    if resume:
                        first(name)
                        original = wait("finished")
                    (other/"arm").touch()
                    if resume:
                        remote("reply",task,"queued","unconsumed")
                    else:
                        first(name,"unconsumed")
                    observed(other/"ready")
                    (other/"ready").unlink()
                    remote("stop",task)
                    paused = wait("stopped")
                    assert paused.get("BeforeLaunch"), paused
                    if resume:
                        assert paused["Thread"]==original["Thread"]
                    # Contradictory native output must invalidate even a positive marker.
                    path = other/"data"/"autodev"/"sessions"/paused["Session"]/"runs"/paused["Run"]
                    (path/"stdout").write_bytes(b'{"type":"turn.started"}\n')
                    rejected = remote("reply",task,"conflict","continue",ok=False)
                    assert "conflicting pre-launch" in rejected["error"], rejected
                    (path/"stdout").write_bytes(b"")
                    # Older results without a positive marker cannot establish non-execution.
                    raw = (path/"result.json").read_bytes()
                    legacy = json.loads(raw)
                    del legacy["BeforeLaunch"]
                    (path/"result.json").write_text(json.dumps(legacy))
                    remote("reply",task,"legacy","continue",ok=False)
                    (path/"result.json").write_bytes(raw)
                    remote("reply",task,"explicit","continue")
                    done = wait("finished")
                    assert done["Session"]==paused["Session"] and done["Run"]!=paused["Run"]
                    assert done["Message"].count("unconsumed")==1 and "continue" in done["Message"]
                    if resume:
                        assert done["Thread"]==original["Thread"]
                    assert remote("reply",task,"explicit","continue")["last"]["Run"]==done["Run"]
                    remote("stop",task,"cancel")
                    remote("reply",task,"cancelled","continue",ok=False)

                def unknown_start(resume):
                    name = "unknown-resume" if resume else "unknown-first"
                    if resume:
                        first(name)
                        wait("finished")
                        remote("reply",task,"uncertain","BEFORE_EVENT")
                    else:
                        first(name,"BEFORE_EVENT")
                    observed(other/"turns.started")
                    (other/"turns.started").unlink()
                    remote("stop",task)
                    paused = wait("stopped")
                    assert "inspect" in paused.get("Issue","") and not paused.get("BeforeLaunch"), paused
                    remote("reply",task,"unsafe","continue",ok=False)
                    assert remote("status",task)["last"]["Run"]==paused["Run"]

                def preserve_done():
                    first("done")
                    done = wait("finished")
                    first("active","HOLD")
                    observed(other/"turns.pid")
                    stopped = subprocess.run([binary,"stop",session],env=env,cwd=repo,
                                             capture_output=True,text=True,timeout=40)
                    assert stopped.returncode==0 or "pending confirmation" in stopped.stderr, stopped
                    assert wait("stopped")["Intent"]=="pause"
                    a = remote("result","done")
                    assert a["same_candidate"] and a["last"]["Status"]=="finished", a
                    assert a["last"]["Intent"]=="pause" and a["last"]["Run"]==done["Run"]
                    assert a["last"]["Stopped"] and not a["pending"]
                    assert a["last"]["Message"]==done["Message"]
                    altered = other/"data"/"autodev"/"sessions"/done["Session"]/"integration"/"changed"
                    altered.touch()
                    assert not remote("result","done",ok=False)["same_candidate"]
                    altered.unlink()
                    invoke("resume",session)
                    assert remote("result","done")["last"]["Run"]==done["Run"]

                gate = other/"gate"
                gate.mkdir()
                env["TEST_GIT"] = shutil.which("git")
                shutil.copy2(tools/("codex.exe" if windows else "codex"),
                             gate/("git.exe" if windows else "git"))
                preserve_done()
                late_reply()
                for resume in (False, True):
                    before_launch(resume)
                    unknown_start(resume)
                env.pop("AUTODEV_SESSION")
                session = new_session()
                tree = sessions/session/"integration"
                task = "platform"
                def at(*args):
                    return git("-C",str(tree),*args)
                def change(name, text):
                    (tree/name).write_text(text)
                    at("add",name)
                    at("commit","-qm","local work")
                    return at("rev-parse","HEAD")
                def wait_for(*ids):
                    return invoke("agent","wait","--timeout","20s",*ids)
                def worker(name):
                    return invoke("agent","start","worker","--task",name,"--prompt","local change")["id"]
                def count():
                    return len((other/"turns").read_text().splitlines())

                policy.write_text(json.dumps({"Enabled":True,"Roots":[str(other/"repos")],
                    "Checks":{"example.invalid/org/repo":{
                        "test":[sys.executable,"check.py"],
                        "syntax":[sys.executable,"-c",
                            "import pathlib,sys; compile(open('check.py').read(),'check.py','exec'); "
                            "sys.exit(int(pathlib.Path(sys.argv[1]).exists()))",str(other/"fail-syntax")],
                        "bad":[sys.executable,"-c","open('check.py','a').write('# corrupt')"]}}}))
                change(".gitignore","build/\n")
                start = change("check.py", "from pathlib import Path\n"
                    "assert Path('platform.txt').exists() and Path('controller.txt').exists()\n"
                    "Path('build').mkdir(exist_ok=True)\nPath('build/proof').touch()\n")
                spec = repo/"spec.txt"
                spec.write_bytes(b"z"*(1024*1024+1))
                submit = ("submit",peer,task,start,"ASK_M2","--mode","develop","--attach","spec.txt")
                remote(*submit[:-1],"../spec.txt",ok=False)
                if not windows:
                    (repo/"link").symlink_to(spec)
                    remote(*submit[:-1],"link",ok=False)
                before = count()
                (other/"truncate").touch()
                remote(*submit,ok=False)
                assert count()==before and remote("status",task)["last"]["Status"]=="missing"
                remote(*submit)
                q = wait_for("remote:"+task)[0]["Last"]
                assert q["Outcome"]=="question" and q["Head"]==start,q
                assert invoke("status",session)["remote_attention"][task]=="question"
                assert remote(*submit)["last"]["Run"]==q["Run"]
                remote(*submit[:6],"verify",*submit[7:],ok=False)
                spec.write_text("different")
                remote(*submit,ok=False)
                assert count()==before+1
                spec.unlink()
                local = worker("controller")
                answer = ("reply",task,"answer","TOOLS Windows")
                remote(*answer)
                both = wait_for(local,"remote:"+task)
                assert both[0]["Result"]["Exit"]==0,both
                result = both[1]["Last"]
                assert result["Thread"]==q["Thread"] and result["Outcome"]=="done",result
                assert remote(*answer)["last"]["Run"]==result["Run"]
                assert not remote("result",task)["same_candidate"]
                invoke("git","integrate","--from",local,"--reason","isolated fixture")
                review_record = other/"data"/"autodev"/"sessions"/q["Session"]/"runs"/result["Review"]["Run"]/"run.json"
                saved = review_record.read_bytes()
                wrong = json.loads(saved)
                wrong["Base"] = base
                review_record.write_text(json.dumps(wrong))
                remote("collect",task,ok=False)
                assert remote("status",task)["last"]["Outcome"]=="blocked"
                review_record.write_bytes(saved)
                product = remote("collect",task)
                assert remote("collect",task)==product
                assert (other/"actions").read_text().splitlines().count("export")==1
                proof = sessions/session/"delegations"/task/("product-"+product["Run"]+".json")
                wrong = json.loads(proof.read_text())
                wrong["Review"]["Head"] = base
                proof.write_text(json.dumps(wrong))
                invoke("git","integrate","--remote",task,ok=False)
                remote("collect",task)
                candidate = invoke("git","integrate","--remote",task)["integrated"]
                assert invoke("git","integrate","--remote",task)["already_integrated"]==candidate
                assert candidate not in (start,result["Head"])
                assert git("rev-parse","HEAD")==base
                remote("reply",task,"D","run test","--base",candidate,"--mode","verify","--check","test")
                local = invoke("git","verify","--",sys.executable,"check.py")["id"]
                both = wait_for(local,"remote:"+task)
                assert both[1]["Last"]["Session"]==q["Session"],both
                proof = remote("confirm",task,local)
                assert proof["commit"]==candidate and proof["tree"]==at("rev-parse","HEAD^{tree}")
                assert proof["local_exit"]==proof["remote"]["Exit"]==0
                assert count()==before+2
                report=invoke("status",session)["report"]
                assert report["Commit"]==candidate and report["Tree"]==proof["tree"]
                assert [line["Conclusion"] for line in report["Checks"]]==["PASS","PASS"],report
                assert report["HumanAcceptance"]=="unrecorded"
                assert remote("desktop",task,"ui","denied")["Conclusion"]=="PENDING"
                snapshot=invoke("usage",session,"--json")["nodes"][peer]
                assert snapshot["observed"]["total_tokens"] is None and snapshot["coverage"]=="unknown"
                assert invoke("status","--refresh",session)["report"]["Nodes"][task]["Connection"]=="online"
                assert invoke("usage",session,"--json")["nodes"][peer]==snapshot
                # A second confirmation must not hide the first, even across resume.
                remote("reply",task,"syntax1","check syntax","--mode","verify","--base",candidate,"--check","syntax")
                assert wait_for("remote:"+task)[0]["Last"]["Outcome"]=="done"
                second=remote("confirm",task,local)
                assert remote("confirm",task,local)==second
                invoke("resume",session)
                invoke("status","--refresh",session)
                def confirmed_checks():
                    report=invoke("status",session)["report"]
                    return [(line["Check"],line["Evidence"]) for line in report["Checks"]
                            if line["Host"]==peer and line["Conclusion"]=="PASS"]
                expected=[(p["remote"]["Check"],"delegations/"+task+"/verified-"+local+"-"+p["remote"]["Run"]+".json")
                          for p in (proof,second)]
                assert sorted(confirmed_checks())==sorted(expected),confirmed_checks()
                first_file=sessions/session/expected[0][1]
                original=first_file.read_bytes()
                first_file.write_text(json.dumps(dict(proof,local_exit=1)))
                assert confirmed_checks()==expected[1:]
                first_file.write_bytes(original)

                # A confirmation predating a failed rerun must never become current again.
                def repeat(name, reply):
                    remote("reply",task,reply,"repeat "+name,"--mode","verify","--base",candidate,"--check",name)
                    return wait_for("remote:"+task)[0]["Last"]
                def rows(*options):
                    report=invoke("status",*options,session)["report"]
                    return sorted((c["Check"],c["Conclusion"],c["Evidence"]) for c in report["Checks"] if c["Host"]==peer)
                marker=other/"fail-syntax"
                marker.touch()
                try:
                    failed=repeat("syntax","syntax2")
                    assert failed["Outcome"]=="failed" and failed["Exit"]==1,failed
                    remote("confirm",task,local,ok=False)
                finally:
                    marker.unlink()
                assert repeat("test","test2")["Outcome"]=="done"
                test=remote("confirm",task,local)["remote"]
                invoke("resume",session)
                runs=task+"/"+failed["Session"]+"/runs/"
                verified="delegations/"+task+"/verified-"+local+"-"
                expected=[("syntax","FAIL",runs+failed["Run"]),("test","PASS",verified+test["Run"]+".json")]
                for actual in (rows("--refresh"),rows()):
                    assert actual==expected,(actual,expected)
                # Move past PreviousResult and leave the new test Run unconfirmed.
                newer=repeat("test","test3")
                assert newer["Outcome"]=="done"
                expected[1]=("test","PENDING",runs+newer["Run"])
                assert rows()==expected,rows()
                retry=repeat("syntax","syntax3")
                assert retry["Outcome"]=="done"
                expected[0]=("syntax","PENDING",runs+retry["Run"])
                assert rows()==expected,rows()
                remote("confirm",task,local)
                expected[0]=("syntax","PASS",verified+retry["Run"]+".json")
                assert rows("--refresh")==expected,rows()
                assert count()==before+2
                print("M2 verified",json.dumps(proof),flush=True)
                (other/"slow").touch()
                then = time.monotonic()
                assert invoke("agent","wait","--any","remote:"+task,local)["ID"]==local
                assert invoke("agent","wait","--timeout","200ms","remote:"+task)["timed_out"]
                assert time.monotonic()-then<5
                (other/"slow").unlink()
                uploads = (other/"uploads").read_text()
                remote("submit",peer,"forbidden",candidate,"test","--mode","verify","--check","unapproved",ok=False)
                task = "verify-only"
                remote("submit",peer,task,candidate,"test","--mode","verify","--check","test")
                assert wait_for("remote:"+task)[0]["Last"]["Outcome"]=="done"
                assert (other/"uploads").read_text()==uploads
                remote("reply",task,"upgrade","edit","--mode","develop",ok=False)
                remote("reply",task,"bad","test","--mode","verify","--check","bad")
                failed = wait_for("remote:"+task)[0]["Last"]
                assert failed["Status"]=="failed" and "source changed" in failed["Issue"],failed
                remote("confirm",task,local,ok=False)
                assert count()==before+2
                if windows:
                    remote("reply",task,"dll","VERIFY_M2 DLL_INIT_FAILURE","--mode","verify")
                    blocked = wait_for("remote:"+task)[0]["Last"]
                    assert blocked["Status"]=="finished" and blocked["Message"].startswith("DONE"),blocked
                    assert blocked["Outcome"]=="blocked" and "0xC0000142" in blocked["Issue"],blocked
                    remote("confirm",task,local,ok=False)
                remote("reply",task,"inspect","VERIFY_M2","--mode","verify")
                inspected = wait_for("remote:"+task)[0]["Last"]
                assert inspected["Outcome"]=="done" and candidate in inspected["Message"]
                if windows:
                    assert inspected["Thread"]==blocked["Thread"] and inspected["Run"]!=blocked["Run"],inspected
                denied=remote("desktop",task,"ui","ended")
                assert denied["Conclusion"]=="PENDING" and "grant" in denied["Reason"],denied
                assert (other/"actions").read_text().splitlines()[-1]=="desktop"
                task = "platform"
                submitted = remote("reply",task,"defect","test","--base",candidate,"--mode","verify","--check","bad")
                waited = wait_for("remote:"+task)
                timed_out = isinstance(waited, dict) and waited.get("timed_out")
                defect = submitted["last"] if timed_out else waited[0]["Last"]
                assert not timed_out and defect.get("Status")=="failed" and "source changed" in (defect.get("Issue") or ""), {
                    "timed_out": timed_out, "Status": defect.get("Status"),
                    "Issue": defect.get("Issue"), "Run": defect.get("Run")}
                repair = ("reply",task,"repair","TOOLS REPAIR","--base",candidate,"--mode","develop")
                remote(*repair)
                corrected = wait_for("remote:"+task)[0]["Last"]
                assert corrected.get("Outcome")=="done" and corrected["Thread"]==q["Thread"],corrected
                assert remote(*repair)["last"]["Run"]==corrected["Run"]
                ledger = other/"data"/"autodev"/"sessions"/q["Session"]/"tasks"/"platform.json"
                assert len(json.loads(ledger.read_text())["Rounds"])==1
                assert remote("collect",task)["Base"]==candidate
                candidate = invoke("git","integrate","--remote",task)["integrated"]
                assert (tree/"platform.txt").read_text().strip()=="repair"
                assert not confirmed_checks(), "previous candidate counted as current"
                task = "conflict"
                remote("submit",peer,task,candidate,"TOOLS","--mode","develop")
                prior = change("conflict.txt","concurrent\n")
                assert wait_for("remote:"+task)[0]["Last"]["Outcome"]=="done"
                remote("collect",task)
                invoke("git","integrate","--remote",task,ok=False)
                assert at("ls-files","-u")
                (tree/"conflict.txt").write_text("combined work\n")
                at("add","conflict.txt")
                at("commit","-qm","resolve conflict")
                revision = at("rev-parse","HEAD")
                resolve = ("git","integrate","--remote",task,"--resolved",revision)
                invoke(*resolve,ok=False)
                review = invoke("agent","start","reviewer","--base",prior,"--head",revision,"--prompt","resolution")["id"]
                wait_for(review)
                assert invoke(*resolve,"--review",review)["integrated"]==revision
                remote("confirm","platform",local,ok=False)
                env.pop("AUTODEV_SESSION")
                advance_failure()
                local_verify_order()
                paused_products()
            remote("remove",peer)
            assert peer not in remote("list")
    print("AutoDev remote smoke passed (mock SSH and Codex, real Git and Runners)")


if __name__ == "__main__":
    test_remote(Path(sys.argv[1]).resolve())
