"""Optional login-only Tk fixture. Never raises a window or injects input."""
import os
from pathlib import Path
import subprocess
import sys
import tkinter as tk

if os.environ.get("AUTODEV_ROLE") != "desktop":
    raise SystemExit("Run as a named desktop check")
revision = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
root = tk.Tk()
root.withdraw()
try:
    output = tk.StringVar()
    button = tk.Button(root, text="Show revision", command=lambda: output.set(revision))
    button.invoke()
    root.update_idletasks()
    if output.get() != revision or root.winfo_viewable():
        raise RuntimeError("revision binding or hidden window check failed")
    print(Path.cwd(), revision, "Tk callback passed", flush=True)
    if sys.argv[1:] == ["--hold"]:
        child = subprocess.Popen([sys.executable, "-I", "-c", "import time; time.sleep(60)"])
        print("check PID", os.getpid(), "child PID", child.pid, flush=True)
        child.wait()
finally:
    root.destroy()
