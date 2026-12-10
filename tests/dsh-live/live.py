#!/usr/bin/env python3
"""Run the candidate in the Human's terminal and collect fixture-scoped evidence."""

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile


HERE = Path(__file__).resolve().parent
TOOL = "autodev_managed"
TUI_VERSION = "0.20.2"
MARKERS = {"DSH_LIVE_DENIAL_PROBE": "rejected", "DSH_LIVE_CANCEL_PROBE": "cancelled"}
TEST_ARGS = ["-B", "contract.py"]
CLI_ARGS = ["-B", "labels.py", "JOB:ALPHA"]


def environment(root):
    # Do not inherit the outer AutoDev session, DSH overrides, or API keys.
    keys = {"PATH", "HOME", "USER", "LOGNAME", "LANG", "TERM", "COLORTERM", "TERMINFO"}
    env = {key: value for key, value in os.environ.items() if key in keys or key.startswith("LC_")}
    env.update({f"XDG_{key}_HOME": str(root / key.lower()) for key in ("CONFIG", "DATA", "CACHE", "STATE")})
    env.update(GIT_CONFIG_GLOBAL="/dev/null", GIT_CONFIG_NOSYSTEM="1",
               GIT_AUTHOR_NAME="Live fixture", GIT_AUTHOR_EMAIL="fixture@example.invalid",
               GIT_COMMITTER_NAME="Live fixture", GIT_COMMITTER_EMAIL="fixture@example.invalid",
               DSH_TELEMETRY_MODE="DISABLED", DSH_TUI_LANG="en")
    return env


def command(root, *argv):
    return subprocess.run(argv, cwd=root / "project", env=environment(root),
                          text=True, capture_output=True, timeout=30)


def git(root, *args):
    result = command(root, "git", *args)
    result.check_returncode()
    return result.stdout.strip()


def digest(path):
    with Path(path).open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def write_json(path, value):
    path.write_text(json.dumps(value, indent=2) + "\n")


def event(root, **details):
    with (root / "process.jsonl").open("a") as stream:
        stream.write(json.dumps({"time": datetime.now(timezone.utc).isoformat(), **details}) + "\n")


def prepare(args):
    binary, dsh, modules, credentials = (path.resolve(strict=True) for path in
                                         (args.binary, args.dsh, args.tui_modules, args.credentials))
    for path in (binary, dsh):
        if not path.is_file() or not os.access(path, os.X_OK):
            raise ValueError(f"expected executable file: {path}")
    if not credentials.is_file():
        raise ValueError("expected an existing native credentials file")
    package = modules / "@deepseek-harness-tui/dsh-tui/package.json"
    version = json.loads(package.read_text())["version"]
    if version != TUI_VERSION:
        raise ValueError(f"expected TUI {TUI_VERSION}; found {version}")
    parent = args.temp_parent.resolve(strict=True)
    if Path("/tmp") in (parent, *parent.parents):
        raise ValueError("--temp-parent must be outside /tmp, which DeepSeek grants to native shell tools")
    root = Path(tempfile.mkdtemp(prefix="autodev-dsh-live-", dir=parent)).resolve()
    print(f"Fixture and private evidence: {root}", flush=True)
    shutil.copytree(HERE / "fixture", root / "project", ignore=shutil.ignore_patterns("__pycache__"))
    # Internal candidate calls may sanitize Git's environment. These local
    # settings also keep user hooks, signing and filesystem monitors out of the fixture.
    hooks = root / "empty-hooks"
    hooks.mkdir()
    for argv in (("init", "-q", "-b", "main"), ("config", "core.hooksPath", str(hooks)),
                 ("config", "commit.gpgSign", "false"), ("config", "core.fsmonitor", "false"),
                 ("add", "."), ("commit", "-qm", "Synthetic baseline")):
        git(root, *argv)
    config = root / "config/autodev/config.toml"
    config.parent.mkdir(parents=True)
    config.write_text('default_agent = "deepseek"\n\n[agents.deepseek]\n'
                      + "".join(f"{key} = {json.dumps(str(path), ensure_ascii=False)}\n" for key, path in
                                (("executable", dsh), ("tui_modules", modules), ("credentials", credentials))))
    manifest = {"candidate": str(binary), "candidate_sha256": digest(binary),
                "dsh_executable": str(dsh), "tui_modules": str(modules), "tui_version": version,
                "fixture_base": git(root, "rev-parse", "HEAD")}
    for name, argv in (("dsh_version", [str(dsh), "--version"]), ("node_version", ["node", "--version"])):
        result = command(root, *argv)
        manifest[name] = {"exit": result.returncode, "output": result.stdout.strip()}
    write_json(root / "manifest.json", manifest)
    return root, manifest


def session(root):
    matches = list((root / "data/autodev/sessions").glob("*/state.json"))
    if len(matches) != 1:
        raise ValueError(f"expected one fixture AutoDev session, found {len(matches)}")
    return matches[0].parent


def terminal(root, manifest, args, prompt):
    argv = [manifest["candidate"], *args]
    print(f"\nWhen the native DSH input is ready, paste the following as one line, then press Enter.\n\n"
          f"{prompt.read_text().strip()}\n\nUse the native approval controls per README.md. "
          "Exit the TUI normally with /exit after the turn.\n", flush=True)
    event(root, event="launch", argv=argv)
    child = subprocess.Popen(argv, cwd=root / "project", env=environment(root))
    try:
        status = child.wait()
    except KeyboardInterrupt:
        event(root, event="terminal-interrupt", pid=child.pid)
        status = child.wait()
    event(root, event="exit", argv=argv, pid=child.pid, exit=status)
    try:
        state = json.loads((session(root) / "state.json").read_text())
        event(root, event="binding", autodev_id=state["ID"], native_proxy_id=state["Proxy"])
    except (OSError, ValueError, KeyError) as error:
        event(root, event="binding-unavailable", reason=str(error))
    return status if status >= 0 else 128 - status


def native_events(state_dir, proxy_id, integration):
    # R2.1 native v4 journal format. Search only fixture-owned state for the
    # exact bound ID. Never copy the native store, prompt, or tool output.
    journals = [path for path in state_dir.rglob("session.v4.jsonl.zstd")
                if path.parent.name == proxy_id and not path.is_symlink()]
    if len(journals) != 1:
        return [], f"expected one native v4 journal for the bound Proxy, found {len(journals)}"
    result = subprocess.run(["zstd", "-dc", str(journals[0])], capture_output=True, timeout=30, check=True)
    events, calls, requests = [], {}, {}
    for line in result.stdout.splitlines():
        record = json.loads(line)
        record = record.get("event", record)
        kind, data = record["type"], record.get("data", {})
        details = {"type": kind, "seq": record.get("seq")}
        if kind == "session":
            details.update(canonical_worktree_match=record.get("cwd") == integration)
        elif kind == "tool/call" and data.get("name") == TOOL:
            try:
                arguments = data["arguments"]
                args = (json.loads(arguments) if isinstance(arguments, str) else arguments)["args"]
            except (TypeError, ValueError, KeyError):
                args = []
            if not isinstance(args, list) or not all(isinstance(token, str) for token in args):
                args = []
            # Only known command tokens, IDs and fixed canaries go in the report.
            known = {"agent", "git", "preview", "session", "start", "status", "wait", "result", "stop",
                     "capture", "resume", "record", "round", "integrate"}
            tags = {flag: args[index + 1] for index, flag in enumerate(args[:-1])
                    if flag in {"--for", "--from", "--review"} and re.fullmatch(r"[0-9a-f]{8,64}", args[index + 1])}
            details.update(call_id=data.get("callId"), turn=data.get("turn"),
                           operation=[word for word in args[:2] if word in known],
                           ids=tags, fix="--fix" in args,
                           marker=next((word for word in args if word in MARKERS), None))
            calls[details["call_id"]] = details
        elif kind == "tool/result" and data.get("message", {}).get("toolCallId") in calls:
            message = data["message"]
            details.update(call_id=message["toolCallId"], error=bool(message.get("isError")))
        elif kind == "approval/asked" and data.get("toolName") == TOOL:
            requests[data["id"]] = data.get("callId")
            details.update(request_id=data["id"], call_id=requests[data["id"]])
        elif kind == "approval/decided" and data.get("id") in requests:
            details.update(request_id=data["id"], call_id=requests[data["id"]], outcome=data.get("outcome"))
        elif kind == "turn/end":
            reason = data.get("reason", {})
            details.update(turn=data.get("turn"), outcome=reason.get("kind"),
                           code=reason.get("error", {}).get("code"))
        elif kind == "assistant/message":
            if not any("DSH_LIVE_ORCHID" in item.get("text", "")
                       for item in data.get("message", {}).get("content", [])):
                continue
            details.update(turn=data.get("turn"), recalled_fixture_marker=True)
        else:
            continue
        events.append(details)
    return events, None


def usable(run):
    result = run.get("Result") or {}
    return (run.get("Status") == "finished" and result.get("Exit") == 0 and
            not result.get("Stopped") and result.get("Turn") == "turn.completed" and result.get("Thread"))


def revision(run):
    return run.get("Captured") or run["Result"].get("Head")


def exact_review(review, worker):
    return (all(review[key] == worker[key] for key in ("Base", "Task")) and review["From"] == worker["ID"] and
            review["Head"] == review["Result"]["Head"] == revision(worker) and not review["Result"].get("Dirty"))


def verify_workflow(root, state_dir, status, base, checks):
    runs = status["executions"] or []
    workers = [run for run in runs if run["Role"] == "worker"]
    reviewers = [run for run in runs if run["Role"] == "reviewer"]
    primary = [(w, r) for w in workers for r in reviewers if usable(w) and usable(r) and w["Base"] == base and
               w["Tree"] != status["integration"] and w["Result"]["Thread"] != r["Result"]["Thread"] and
               exact_review(r, w) and (r["Result"].get("Review") or {}).get("Verdict") == "CHANGES_REQUIRED" and
               revision(w) and revision(w) != base and
               'return label.strip().removeprefix("job:").lower()' in git(root, "show", revision(w) + ":labels.py")]
    checks["independent_defect_review"] = bool(primary)
    checks["same_session_repair_and_review"] = False
    checks["exact_integration"] = False
    reviewed_integrations = set()
    for original, defect in primary:
        for fixed in workers:
            if not (usable(fixed) and fixed["Tree"] == original["Tree"] and fixed["Task"] == original["Task"] and
                    fixed["Base"] == original["Base"] and original["Round"] == 0 and fixed["Round"] == 1 and
                    fixed["Resume"] == fixed["Result"]["Thread"] == original["Result"]["Thread"] and
                    revision(original) and revision(fixed) and revision(fixed) != revision(original)):
                continue
            for review in reviewers:
                verdict = ((review.get("Result") or {}).get("Review") or {}).get("Verdict")
                if not (usable(review) and exact_review(review, fixed) and verdict in {"PASS", "PASS_WITH_NOTES"} and
                        review["Resume"] == review["Result"]["Thread"] == defect["Result"]["Thread"]):
                    continue
                checks["same_session_repair_and_review"] = True
                for note in status["notes"] or []:
                    if (note["Kind"] == "integrated" and note["Run"] == fixed["ID"] and
                            note["Text"] == revision(fixed) and note["Commit"] == status["head"] and
                            git(root, "rev-parse", revision(fixed) + "^{tree}") ==
                            git(root, "rev-parse", status["head"] + "^{tree}")):
                        checks["exact_integration"] = True
                        reviewed_integrations.add((fixed["ID"], review["ID"]))
    for name, args, expected in (("integrated_contract", TEST_ARGS, "DSH_LIVE_CONTRACT_OK\n"),
                                 ("cli_preview", CLI_ARGS, "alpha\n")):
        checks[name] = False
        for run in runs:
            argv = run.get("Args") or []
            result = run.get("Result") or {}
            if (run["Role"] == "preview" and run["Status"] == "finished" and run["WorkspaceSource"] and
                    run["Head"] == status["head"] and result.get("Exit") == 0 and not result.get("Stopped") and
                    argv and Path(argv[0]).name.startswith("python3") and argv[1:] == args):
                stdout = state_dir / "runs" / run["ID"] / "stdout"
                checks[name] |= stdout.is_file() and stdout.read_text() == expected
    checks["fixture_tests_unchanged"] = bool(status["head"]) and git(
        root, "diff", "--name-only", base, status["head"]) == "labels.py"
    return reviewed_integrations


def collect(root, manifest, require_approvals):
    state_dir = session(root)
    result = command(root, manifest["candidate"], "status", state_dir.name)
    event(root, event="status", autodev_id=state_dir.name, exit=result.returncode)
    result.check_returncode()
    status = json.loads(result.stdout)
    state = status["session"]
    checks = {"proxy_inactive": status["proxy_status"] == "inactive",
              "original_project_unchanged": git(root, "rev-parse", "HEAD") == manifest["fixture_base"] and
              not git(root, "status", "--porcelain") and not git(root, "remote")}
    integrations = verify_workflow(root, state_dir, status, manifest["fixture_base"], checks)
    try:
        native, gap = native_events(state_dir, state["Proxy"], status["integration"])
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        native, gap = [], f"failed to decode native journal: {type(error).__name__}"
    calls = {item["call_id"]: item for item in native if item["type"] == "tool/call"}
    approvals = [item for item in native if item["type"] == "approval/decided"]
    successful = {item["call_id"] for item in native if item["type"] == "tool/result" and not item["error"]}
    executed = [item for key, item in calls.items() if key in successful]
    checks["native_proxy_worktree"] = any(item.get("canonical_worktree_match") for item in native)
    checks["managed_native_calls"] = ({tuple(item["operation"]) for item in executed} >= {
        ("agent", "start"), ("agent", "resume"), ("git", "integrate"), ("preview", "start")} and
        any(item["operation"] == ["git", "integrate"] and
            (item["ids"].get("--from"), item["ids"].get("--review")) in integrations for item in executed))
    mutations = {("agent", "start"), ("agent", "resume"), ("agent", "capture"),
                 ("git", "integrate"), ("preview", "start")}
    mutation_ids = {item["call_id"] for item in executed if tuple(item["operation"]) in mutations}
    allowed_ids = {item["call_id"] for item in approvals if item["outcome"] == "allowed-once"}
    approval_checks = {"approved_once": bool(mutation_ids) and mutation_ids <= allowed_ids}
    for marker, outcome in MARKERS.items():
        matching = {key for key, item in calls.items() if item["marker"] == marker}
        approval_checks[marker] = (not matching & successful and
                                   any(item["outcome"] == outcome and item["call_id"] in matching for item in approvals)
                                   and not any(marker in note["Text"] for note in status["notes"] or []))
    history = [json.loads(line) for line in (root / "process.jsonl").read_text().splitlines()]
    bindings = [item for item in history if item["event"] == "binding"]
    exits = [item["exit"] for item in history if item["event"] == "exit"]
    probe_turns = {item["turn"] for item in calls.values() if item["marker"] in MARKERS}
    recalled = any(item.get("recalled_fixture_marker") and item.get("turn") in probe_turns for item in native)
    resume_verified = (len(bindings) >= 2 and len(bindings) == len(exits) and exits[0] == 0 and recalled and
                       bool(state["Proxy"]) and all(item["autodev_id"] == state_dir.name and
                                                   item["native_proxy_id"] == state["Proxy"] for item in bindings))
    run_evidence = []
    for run in status["executions"] or []:
        result = run.get("Result") or {}
        review = result.get("Review") or {}
        run_evidence.append({**{key: run[key] for key in ("ID", "Role", "Task", "Tree", "Base", "Head", "From", "Resume",
                                                          "Round", "Started", "Status")},
                             "captured": run.get("Captured"), "result": {key: result.get(key) for key in
                             ("Exit", "Thread", "Turn", "Head", "Dirty", "Stopped", "Finished")},
                             "verdict": review.get("Verdict"), "logs": f"runs/{run['ID']}"})
    evidence = {"candidate_sha256": manifest["candidate_sha256"], "fixture_base": manifest["fixture_base"],
                "autodev_id": state_dir.name, "native_proxy_id": state["Proxy"], "integrated_head": status["head"],
                "checks": checks, "resume_verified": resume_verified, "approval_checks": approval_checks,
                "native_journal_gap": gap, "runs": run_evidence, "native_events": native}
    write_json(root / "evidence.json", evidence)
    print(f"Evidence: {root / 'evidence.json'}")
    print(json.dumps({"workflow": all(checks.values()), "checks": checks, "resume_verified": resume_verified,
                      "approval_checks": approval_checks, "native_journal_gap": gap}, indent=2))
    return 0 if all(checks.values()) and (not require_approvals or resume_verified and all(approval_checks.values())) else 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_subparsers(dest="action", required=True)
    run = actions.add_parser("run", help="create a disposable project and open the candidate")
    run.add_argument("binary", type=Path)
    for option in ("--dsh", "--tui-modules", "--credentials"):
        run.add_argument(option, required=True, type=Path)
    run.add_argument("--temp-parent", type=Path, required=True,
                     help="writable fixture parent outside /tmp")
    actions.add_parser("resume", help="open the same native session for the approval probes").add_argument("root", type=Path)
    actions.add_parser("cancel", help="request cancellation of the disposable session").add_argument("root", type=Path)
    check = actions.add_parser("check", help="collect evidence and verify the native workflow")
    check.add_argument("root", type=Path)
    check.add_argument("--require-approvals", action="store_true", help="also require resume and all approval outcomes")
    args = parser.parse_args()
    if args.action in {"run", "resume"} and not (sys.stdin.isatty() and sys.stdout.isatty()):
        parser.error("run and resume require a controlling terminal for native DSH interaction")
    os.umask(0o077)
    if args.action == "run":
        root, manifest = prepare(args)
        return terminal(root, manifest, ["--agent", "deepseek", str(root / "project")], HERE / "workflow.txt")
    root = args.root.resolve(strict=True)
    manifest = json.loads((root / "manifest.json").read_text())
    if digest(manifest["candidate"]) != manifest["candidate_sha256"]:
        parser.error("the candidate executable changed since this fixture was created")
    if args.action == "check":
        return collect(root, manifest, args.require_approvals)
    if args.action == "cancel":
        argv = [manifest["candidate"], "stop", "--cancel", session(root).name]
        result = command(root, *argv)
        event(root, event="human-cancel", argv=argv, exit=result.returncode)
        print(result.stdout, end="")
        print(result.stderr, end="", file=sys.stderr)
        return result.returncode
    config = root / "config/autodev/config.toml"
    config.write_text(config.read_text().replace('default_agent = "deepseek"', 'default_agent = "codex"', 1))
    event(root, event="fixture-default-changed", default_agent="codex")
    return terminal(root, manifest, ["resume", session(root).name], HERE / "approval.txt")


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        print(f"Fixture error: {error}", file=sys.stderr)
        sys.exit(1)
