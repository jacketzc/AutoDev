#!/usr/bin/env python3
"""Exercise desktop authorization, instance ownership and Proxy exit with harmless commands."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

exe=Path(sys.argv[1]).resolve()
with tempfile.TemporaryDirectory(prefix="autodev-desktop-test-") as temp:
    root=Path(temp)
    repo=root/"repo"
    repo.mkdir()
    tools=root/"bin"
    tools.mkdir()
    shutil.copy2(Path(__file__).with_name("fake-codex.py"),tools/"codex")
    env=dict(os.environ,PATH=str(tools)+":"+os.environ["PATH"],
             XDG_DATA_HOME=str(root/"data"),XDG_CONFIG_HOME=str(root/"config"),
             AUTODEV_TEST_TRACE=str(root/"proxy-trace"),GIT_AUTHOR_NAME="Fixture",
             GIT_AUTHOR_EMAIL="fixture@example.invalid",GIT_COMMITTER_NAME="Fixture",
             GIT_COMMITTER_EMAIL="fixture@example.invalid")
    for key in ("AUTODEV_CONFIG_FILE","AUTODEV_SESSION","AUTODEV_ROLE"):
        env.pop(key,None)
    config=root/"config/autodev/config.toml"
    config.parent.mkdir(parents=True)
    sessions=root/"data/autodev/sessions"
    for args in (["init","-b","main"],["commit","--allow-empty","-m","baseline"]):
        subprocess.run(["git",*args],cwd=repo,env=env,check=True,capture_output=True)

    def wait(probe):
        for _ in range(95):
            if value:=probe():
                return value
            time.sleep(.1)
        raise RuntimeError("condition timed out")

    def proxy(quit_file):
        before=set(sessions.glob("*"))
        child=subprocess.Popen([exe],cwd=repo,env=dict(env,AUTODEV_TEST_PROXY_EXIT=str(quit_file)),
                               stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        def ready():
            for session in set(sessions.glob("*"))-before:
                if (session/"proxy.json").exists() and json.loads((session/"proxy.json").read_text())["Child"]["PID"]:
                    return session
        return child,wait(ready)

    def call(session,*args,ok=True):
        output=subprocess.run([exe,*args],cwd=repo,env=dict(env,AUTODEV_SESSION=session.name),
                              check=False,capture_output=True,text=True,timeout=10)
        assert (output.returncode==0)==ok,(args,output.stdout,output.stderr)
        return json.loads(output.stdout)
    def result(session,instance):
        path=session/"runs"/instance/"result.json"
        return json.loads(path.read_text()) if path.exists() else None

    quit_first=root/"close-first"
    quit_second=root/"close-second"
    p1,s1=proxy(quit_first)
    p2,s2=proxy(quit_second)
    try:
        assert "scope first" in call(s1,"desktop","run","--","true",ok=False)["error"]
        call(s1,"desktop","grant","--scope","first temporary fixture")
        call(s2,"desktop","grant","--scope","second temporary fixture")
        one=call(s1,"desktop","run","--","sleep","25")["id"]
        assert "resource_busy" in call(s2,"desktop","run","--","true",ok=False)["error"]
        call(s1,"desktop","revoke")
        assert wait(lambda:result(s1,one))["Stopped"]
        two=call(s2,"desktop","run","--","true")["id"]
        assert wait(lambda:result(s2,two))["Exit"]==0
        assert "already used" in call(s2,"desktop","run","--","true",ok=False)["error"]

        config.write_text('desktop_control = "session"\n')
        call(s1,"desktop","grant","--scope","fixture until this Proxy exits")
        probe=call(s1,"desktop","run","--","true")["id"]
        assert wait(lambda:result(s1,probe))["Exit"]==0
        ongoing=call(s1,"desktop","run","--","sleep","25")["id"]
        background=call(s1,"agent","start","worker","--task","background","--prompt","AFTER_PROXY_EXIT")["id"]
        quit_first.touch()
        assert p1.wait(timeout=8)==0
        assert wait(lambda:result(s1,ongoing))["Stopped"]
        assert wait(lambda:result(s1,background))["Turn"]=="turn.completed"
        assert (s1/"trees/background/background.txt").read_text()=="AFTER_PROXY_EXIT\n"

        config.write_text('desktop_control = "disabled"\n')
        assert "disabled" in call(s2,"desktop","grant","--scope","fixture",ok=False)["error"]
        assert "disabled" in call(s2,"desktop","run","--","true",ok=False)["error"]
    finally:
        for child,sentinel in ((p1,quit_first),(p2,quit_second)):
            sentinel.touch()
            if child.poll() is None:
                child.wait(timeout=12)
print("Desktop policy passed (real process leases and revocation, harmless automation fixture)")
