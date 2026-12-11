"""Restrict the DSH tool process, then exec the original native sandbox argv."""
import ctypes as c
import errno
import json
import os
import resource
import socket
import stat
import sys
from pathlib import Path


# Linux x86-64 UAPI. ABI 6 adds Landlock signal scoping.
CREATE_RULESET, ADD_RULE, RESTRICT_SELF = 444, 445, 446
READ = (1 << 0) | (1 << 2)
READ_DIR = 1 << 3
WRITE_FILE = (1 << 1) | (1 << 14)
WRITE_DIR = WRITE_FILE | sum(1 << bit for bit in (4, 5, 7, 8, 9, 10, 12, 13))
HANDLED_FS = (1 << 16) - 1
ALLOW_FILE = READ | WRITE_FILE
LIBC = c.CDLL(None, use_errno=True)
LIBC.syscall.restype = c.c_long


class Ruleset(c.Structure):
    _fields_ = [("fs", c.c_uint64), ("net", c.c_uint64), ("scoped", c.c_uint64)]


class PathRule(c.Structure):
    _pack_ = 1
    _fields_ = [("access", c.c_uint64), ("fd", c.c_int32)]


def checked(result):
    if result < 0:
        error = c.get_errno()
        raise OSError(error, os.strerror(error))
    return result


def restrict_files(policy, launcher):
    if checked(LIBC.syscall(CREATE_RULESET, 0, 0, 1)) < 6:
        raise RuntimeError("Linux Landlock ABI 6 or later is required")
    rules = Ruleset(HANDLED_FS, 0, 2)  # LANDLOCK_SCOPE_SIGNAL
    fd = checked(LIBC.syscall(CREATE_RULESET, c.byref(rules), c.c_size_t(c.sizeof(rules)), 0))
    readonly = [*policy["ReadOnly"], policy["Scratch"]]
    if launcher is not None:
        readonly.append(launcher)
    try:
        for paths, writable in ((readonly, False), (policy["ReadWrite"], True)):
            for path in paths:
                try:
                    target = os.open(path, os.O_PATH | os.O_CLOEXEC)
                except FileNotFoundError:
                    if path.startswith("/etc/") or path in ("/sbin", "/lib64"):
                        continue
                    raise
                try:
                    is_dir = stat.S_ISDIR(os.fstat(target).st_mode)
                    access = READ | (READ_DIR if is_dir else 0)
                    if writable:
                        access |= WRITE_DIR if is_dir else WRITE_FILE
                    if not is_dir:
                        access &= ALLOW_FILE
                    rule = PathRule(access, target)
                    checked(LIBC.syscall(ADD_RULE, fd, 1, c.byref(rule), 0))
                finally:
                    os.close(target)
        checked(LIBC.prctl(38, 1, 0, 0, 0))  # PR_SET_NO_NEW_PRIVS
        checked(LIBC.syscall(RESTRICT_SELF, fd, 0))
    finally:
        os.close(fd)


def restrict_syscalls():
    lib = c.CDLL("libseccomp.so.2")
    lib.seccomp_init.argtypes = [c.c_uint32]
    lib.seccomp_init.restype = c.c_void_p
    lib.seccomp_rule_add.argtypes = [c.c_void_p, c.c_uint32, c.c_int, c.c_uint]
    lib.seccomp_syscall_resolve_name.argtypes = [c.c_char_p]
    lib.seccomp_load.argtypes = [c.c_void_p]
    lib.seccomp_release.argtypes = [c.c_void_p]
    ctx = lib.seccomp_init(0x7FFF0000)  # SCMP_ACT_ALLOW
    if not ctx:
        raise RuntimeError("seccomp_init")
    try:
        for name in (
            b"socket", b"socketpair", b"connect", b"sendto", b"sendmsg",
            b"sendmmsg", b"recvmsg", b"recvmmsg", b"io_uring_setup", b"pidfd_getfd",
            b"ptrace", b"process_vm_readv", b"process_vm_writev", b"bpf", b"perf_event_open",
            b"shmget", b"shmat", b"shmctl", b"msgget", b"msgsnd", b"msgrcv", b"msgctl",
            b"semget", b"semop", b"semctl", b"semtimedop",
            b"setsid", b"setpgid", b"unshare", b"setns",
            b"mount", b"umount2", b"pivot_root", b"open_tree", b"move_mount",
            b"fsopen", b"fsconfig", b"fsmount", b"fspick", b"mount_setattr",
            # Landlock does not mediate these metadata writes.
            b"chmod", b"fchmod", b"fchmodat", b"fchmodat2",
            b"chown", b"lchown", b"fchown", b"fchownat",
            b"utime", b"utimes", b"futimesat", b"utimensat",
            b"setxattr", b"lsetxattr", b"fsetxattr", b"removexattr", b"lremovexattr", b"fremovexattr",
        ):
            syscall = lib.seccomp_syscall_resolve_name(name)
            if syscall < 0 or lib.seccomp_rule_add(ctx, 0x00050000 | errno.EPERM, syscall, 0) != 0:
                raise RuntimeError(f"seccomp rule unavailable for {name.decode()}")
        if lib.seccomp_load(ctx) != 0:
            raise RuntimeError("seccomp_load")
    finally:
        lib.seccomp_release(ctx)


def main():
    if sys.argv[1:] == ["--check-host"]:
        restrict_syscalls()
        restrict_files({"ReadOnly": [], "ReadWrite": [], "Scratch": os.getcwd()}, None)
        return
    session, policy_path, *argv = sys.argv[1:]
    with open(policy_path, encoding="utf-8") as stream:
        policy = json.load(stream)
    # R1 permits the unnamed Unix socketpairs libuv uses for local stdio.
    for fd in range(3):
        if stat.S_ISSOCK(os.fstat(fd).st_mode):
            with socket.socket(fileno=os.dup(fd)) as transport:
                if transport.family != socket.AF_UNIX or transport.getsockname() or transport.getpeername():
                    raise RuntimeError("unexpected socket on tool stdio")
    os.closerange(3, resource.getrlimit(resource.RLIMIT_NOFILE)[0])
    if os.getsid(0) != int(session):
        raise RuntimeError("tool must remain in the Runner process session")
    probe = argv == ["--probe"]
    cwd = Path.cwd()
    roots = (Path(policy["Tree"]), Path(policy["Scratch"]))
    if not any(cwd.is_relative_to(root) for root in roots):
        raise RuntimeError("tool working directory is outside the worktree and private temporary space")
    if not probe:
        os.setpgid(0, 0)
        os.umask(0o077)
    # Resolve libseccomp before the filesystem boundary, then install both
    # layers before passing any model-controlled command to the native runner.
    restrict_syscalls()
    restrict_files(policy, None if probe else argv[0])
    if not probe:
        scratch = policy["Scratch"]
        os.execve(argv[0], argv, {
            "PATH": policy["ToolPath"],
            "HOME": scratch, "TMPDIR": scratch, "LANG": "C.UTF-8",
            "GIT_OPTIONAL_LOCKS": "0", "PYTHONDONTWRITEBYTECODE": "1",
            "GOTOOLCHAIN": "local",
        })


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, ValueError, IndexError, KeyError) as error:
        print("AutoDev DSH tool isolation failed:", error, file=sys.stderr)
        sys.exit(125)
