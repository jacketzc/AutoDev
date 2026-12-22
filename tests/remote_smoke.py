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
                return json.loads(p.stdout) if p.stdout.startswith("{") else p.stderr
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
            before = set(sessions.glob("*"))
            invoke()
            session = (set(sessions.glob("*"))-before).pop().name
            env["AUTODEV_SESSION"] = session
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
            remote("reply",task,"continue","resume")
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
            assert wait("stopped")["Intent"]=="cancel"
            assert len((other/"turns").read_text().splitlines())==4
            env.pop("AUTODEV_SESSION")
            remote("remove",peer)
            assert peer not in remote("list")
    print("AutoDev remote smoke passed (mock SSH and Codex, real Git and Runners)")


if __name__ == "__main__":
    test_remote(Path(sys.argv[1]).resolve())
