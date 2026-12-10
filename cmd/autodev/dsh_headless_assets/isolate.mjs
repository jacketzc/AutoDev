// R1 wraps the DSH sandbox provider's result. The additional tool-only
// restrictions leave both the original sandbox invocation and the model route
// in place. These hooks are verified against the pinned rc.5 packages.
import { spawn, spawnSync } from "node:child_process";
import { readFileSync, realpathSync, statSync } from "node:fs";
import { join, relative, isAbsolute } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const policyFile = fileURLToPath(new URL("policy.json", import.meta.url));
const policy = JSON.parse(readFileSync(policyFile, "utf8"));
const script = fileURLToPath(new URL("isolate.py", import.meta.url));
const python = "/usr/bin/python3";
const failure = "AutoDev DSH tool isolation failed:";
const { Packages, Mode, Tree, Scratch } = policy;
const load = (name) => import(pathToFileURL(join(Packages, name, "lib/index.js")));
const { LocalSandboxProvider } = await load("dsh-sandbox-local");
const { SandboxBashExecutor } = await load("dsh-bash-sandbox");
const { LocalSubprocessRuntime } = await load("dsh-subprocess-local");
const { LocalCredentialProvider } = await load("dsh-credentials-local");
const { ToolsService } = await load("dsh-tools");
const { default: SandboxedFileSystem } = await load("dsh-fs-sandbox");
const { launcherPath, probe } = await load("node-addon-system");

const nativeConfine = LocalSandboxProvider.prototype.confine;
const nativeExecute = SandboxBashExecutor.prototype.execute;
const nativeSpawn = LocalSubprocessRuntime.prototype.spawn;
const nativeView = ToolsService.prototype.view;
const nativeStreamText = SandboxedFileSystem.prototype.streamText;
const launcher = launcherPath();
const session = readFileSync("/proc/self/stat", "utf8").split(") ").at(-1).split(" ")[3];
const toolEnv = { PATH: "/usr/local/bin:/usr/bin:/bin", LANG: "C.UTF-8" };
const prefix = ["-I", script, session, policyFile];

function inWorktree(target) {
  const path = relative(Tree, target);
  return path !== ".." && !path.startsWith("../") && !isAbsolute(path);
}

if (process.platform !== "linux" || process.arch !== "x64" || process.cwd() !== Tree ||
    [nativeConfine, nativeExecute, nativeSpawn, nativeView, nativeStreamText].some((method) => typeof method !== "function") ||
    probe(launcher) !== "full") {
  throw new Error(failure + " verified native Landlock provider unavailable");
}
try {
  const dotenv = realpathSync(join(Tree, ".env"));
  if (!inWorktree(dotenv) || !statSync(dotenv).isFile()) {
    throw new Error(failure + " project .env must be a regular file inside the worktree");
  }
} catch (error) {
  if (error.code !== "ENOENT") throw error;
}
const preflight = spawnSync(python, [...prefix, "--probe"], { env: toolEnv, timeout: 5000 });
if (preflight.status !== 0) {
  throw new Error(failure + " " + String(preflight.stderr || preflight.error || "kernel preflight failed").trim());
}

LocalSandboxProvider.prototype.confine = async function (argv, nativePolicy, signal) {
  const extraRoots = nativePolicy.additionalWritableRoots ?? [];
  if (nativePolicy.mode !== Mode || nativePolicy.workspaceRoot !== Tree ||
      (Mode === "workspace-write" ? extraRoots.length !== 1 || extraRoots[0] !== Scratch : extraRoots.length !== 0)) {
    throw new Error(failure + " native role or workspace mismatch");
  }
  // Prefer the verified native Landlock runner for this bounded profile.
  this.internals.probeBwrap = () => false;
  const native = await nativeConfine.call(this, argv, nativePolicy, signal);
  if (native.enforcement !== "full" || native.argv[0] !== launcher || native.argv.length <= argv.length) {
    throw new Error(failure + " native Landlock enforcement unavailable");
  }
  return {
    ...native,
    argv: [python, ...prefix, ...native.argv],
    runnerFailureRules: [
      ...(native.runnerFailureRules ?? []),
      { allowedExitCodes: [125], fatalSignatures: [failure] },
    ],
  };
};

SandboxBashExecutor.prototype.execute = function (spec) {
  if (spec.sandboxPolicy?.mode !== Mode) throw new Error(failure + " unexpected Bash permission mode");
  return nativeExecute.call(this, spec);
};

LocalSubprocessRuntime.prototype.spawn = function (spec) {
  if (spec.argv[0] !== python || prefix.some((arg, i) => spec.argv[i + 1] !== arg)) {
    throw new Error(failure + " unexpected subprocess");
  }
  // DSH's ordinary POSIX fallback uses a detached process group. The
  // launcher creates its own group inside the existing Runner session so
  // both DSH group teardown and the AutoDev Runner can observe the tools.
  this.selectContainmentMode = () => "fallback";
  this.internals.spawn = (program, args, options) =>
    spawn(program, args, { ...options, detached: false, env: toolEnv });
  return nativeSpawn.call(this, spec);
};

ToolsService.prototype.view = function (scope) {
  const view = nativeView.call(this, scope);
  for (const key of ["visible", "registrations"]) {
    for (const name of view[key].keys()) {
      if (name !== "bash") view[key].delete(name);
    }
  }
  for (const name of view.knownNames) {
    if (name !== "bash") view.knownNames.delete(name);
  }
  for (const name of view.restrictableNames) {
    if (name !== "bash") view.restrictableNames.delete(name);
  }
  return view;
};

// Native instruction discovery reads resolved targets in the model process.
// Preserve worktree AGENTS.md, while excluding symlinks to private files.
SandboxedFileSystem.prototype.streamText = async function (target, ...args) {
  if (!inWorktree(target.targetKey)) {
    throw new Error("AutoDev DSH instruction content must resolve inside the worktree");
  }
  return nativeStreamText.call(this, target, ...args);
};

// The rc.5 account adapter may invalidate a rejected login. This run may
// consume the existing store reference. Login and mutations belong to the
// human's native account interface.
for (const method of ["set", "unset", "modifyRecord", "deleteRecord"]) {
  if (typeof LocalCredentialProvider.prototype[method] !== "function") {
    throw new Error(failure + " native credential provider API changed");
  }
  LocalCredentialProvider.prototype[method] = async function () {
    throw new Error("AutoDev DSH credential store is read-only; use the native login interface");
  };
}
