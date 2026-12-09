#!/usr/bin/env python3
"""Verify real CLI/Web/Tk candidates and PID ownership with a fixture Codex launcher."""
import http.client
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import time

exe=Path(sys.argv[1]).resolve()
with tempfile.TemporaryDirectory(prefix="autodev-preview-") as temp:
    root=Path(temp)
    tools=root/"bin"
    tools.mkdir()
    shutil.copy2(Path(__file__).with_name("fake-codex.py"),tools/"codex")
    env=dict(os.environ,XDG_DATA_HOME=str(root/"data"),XDG_CONFIG_HOME=str(root/"config"),
             AUTODEV_TEST_TRACE=str(root/"proxy-trace"),PATH=str(tools)+":"+os.environ["PATH"],
             GIT_AUTHOR_NAME="Preview fixture",GIT_AUTHOR_EMAIL="preview@example.invalid",
             GIT_COMMITTER_NAME="Preview fixture",GIT_COMMITTER_EMAIL="preview@example.invalid")
    for key in ("AUTODEV_CONFIG_FILE","AUTODEV_SESSION","AUTODEV_ROLE"):
        env.pop(key,None)
    sessions=root/"data/autodev/sessions"

    def command(argv,repo):
        return subprocess.run(argv,env=env,cwd=repo,check=True,text=True,capture_output=True,timeout=12).stdout
    def create(name,script):
        repo=root/name
        repo.mkdir()
        (repo/"app.py").write_text(script)
        for args in (["init","-b","main"],["add","app.py"],["commit","-m",name]):
            command(["git",*args],repo)
        before=set(sessions.glob("*"))
        command([str(exe)],repo)
        state=(set(sessions.glob("*"))-before).pop()
        return repo,state,command(["git","rev-parse","HEAD"],repo).strip()
    def run(repo,state,*args):
        result=subprocess.run([exe,*args],env=dict(env,AUTODEV_SESSION=state.name),cwd=repo,
                              check=True,text=True,capture_output=True,timeout=12)
        return json.loads(result.stdout)
    def until(probe):
        for _ in range(100):
            result=probe()
            if result:
                return result
            time.sleep(.07)
        raise RuntimeError("preview verification timed out")
    def completed(repo,state,instance):
        value=run(repo,state,"preview","status",instance)["execution"]
        return value if value["Status"]=="finished" else None
    def start(repo,state,head,*args):
        value=run(repo,state,"preview","start","--source","--",*args)
        assert value["commit"]==head
        return value["id"],Path(value["logs"])
    def stop(repo,state,instance):
        run(repo,state,"preview","stop",instance)
        assert until(lambda: completed(repo,state,instance))["Result"]["Stopped"]

    repo,state,head=create("cli","print('candidate-cli')\n")
    instance,logs=start(repo,state,head,"/usr/bin/python3","app.py")
    assert until(lambda: completed(repo,state,instance))["Result"]["Exit"]==0
    assert (logs/"stdout").read_text()=="candidate-cli\n"
    print("CLI",head,"printed candidate-cli",flush=True)

    with socket.socket() as listener:
        listener.bind(("127.0.0.1",0))
        port=listener.getsockname()[1]
    repo,state,head=create("web",
        "from http.server import HTTPServer, BaseHTTPRequestHandler\n"
        "class Handler(BaseHTTPRequestHandler):\n"
        " def do_GET(self):\n"
        "  self.send_response(200); self.end_headers(); self.wfile.write(b'candidate-web')\n"
        f"HTTPServer(('127.0.0.1',{port}),Handler).serve_forever()\n")
    instance,_=start(repo,state,head,"/usr/bin/python3","app.py")
    def web_response():
        conn=http.client.HTTPConnection("127.0.0.1",port,timeout=.3)
        try:
            conn.request("GET","/")
            response=conn.getresponse()
            return response.status,response.read()
        except OSError:
            return None
        finally:
            conn.close()
    try:
        assert until(web_response)==(200,b"candidate-web")
        print("Web",head,"returned HTTP 200 and candidate-web",flush=True)
    finally:
        stop(repo,state,instance)

    title=f"AutoDev managed candidate {root.name}"
    repo,state,head=create("desktop",
        "import tkinter as tk\n"
        f"root=tk.Tk(); root.title({title!r}); tk.Label(root,text='Actual AutoDev candidate').pack(padx=30,pady=20)\n"
        "root.mainloop()\n")
    instance,_=start(repo,state,head,"/usr/bin/python3","app.py")
    def window():
        return title in command(["xwininfo","-root","-tree"],repo)
    try:
        assert until(window)
        print("Desktop",head,"mapped candidate window",flush=True)
        new=run(repo,state,"preview","restart",instance)
        assert new["commit"]==head and new["id"]!=instance
        instance=new["id"]
        assert until(window)
        print("Desktop restart mapped a fresh owned instance",flush=True)
    finally:
        stop(repo,state,instance)
    assert until(lambda: not window())
