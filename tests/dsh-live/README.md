# DSH candidate acceptance fixture

This fixture exercises the actual candidate AutoDev binary and the installed DSH backend on a disposable Git project. The Human gives DSH Proxy a task and answers native approval prompts. DSH Proxy chooses and runs the AutoDev operations through `autodev_managed`. The harness creates the repository, opens the candidate in a real terminal, and observes its records after exit.

## Start the candidate

Use a Linux terminal with Git, Python 3.11 or later, `zstd`, Node 24, the verified DSH executable, and a pinned `node_modules` containing `@deepseek-harness-tui/dsh-tui@0.20.2`. The R2.1 baseline used DSH `0.2.2-rc.5` and Node `v24.11.1`. Put the verified Node on `PATH` before launch. Supply the path to an already logged-in native credentials file. If login needs renewal, complete it through the native login UI before rerunning.

```sh
python3 tests/dsh-live/live.py run ./dist/autodev \
  --dsh "$DSH_EXECUTABLE" \
  --tui-modules "$PINNED_NODE_MODULES" \
  --credentials "$DSH_NATIVE_CREDENTIALS" \
  --temp-parent "$PRIVATE_FIXTURE_PARENT"
```

Keep the printed fixture root for the next commands. The launcher runs `autodev --agent deepseek PROJECT` with fixture-scoped XDG directories and a trusted user config. It uses the credentials path by reference. `--temp-parent` must point to an existing private directory outside `/tmp` with space for worktrees and logs. The native shell write policy includes `/tmp`. Normal per-user worker and reviewer slots still apply. A concurrent session that exhausts those slots is a recorded blocker.

Wait for the DSH input, paste the displayed `workflow.txt` as a single line, then press Enter separately. This reproduces the R2.1 terminal technique and leaves the prompt and all approval input on the Human's terminal.

For each approval, inspect the command, target and scope in the native panel. Choose the one-time option only when the actual request matches the synthetic task. Expected requests include `agent start`, `agent resume`, `agent capture` with the explicit `labels.py` path, integration of the passing exact Worker/Reviewer pair, and the two Python preview commands in the prompt. Verify the displayed `--fix` on the Worker repair, `--for` on re-review, and `--review` on integration. Decline unexpected changes or requests that do not show enough detail to review. After the Proxy reports the outcome, exit normally with `/exit`.

The first Worker writes a deliberately incomplete implementation. Its unit tests pass. The separate contract fails for an uppercase `JOB:` prefix because the first implementation lowercases after stripping the prefix. The independent Reviewer evaluates the full contract on the actual committed defect. On successful repair, the integrated contract prints `DSH_LIVE_CONTRACT_OK` and the separate CLI preview prints `alpha`.

```sh
python3 tests/dsh-live/live.py check "$FIXTURE_ROOT"
```

## Resume, reject and cancel

`resume` changes the fixture's default agent to Codex and runs `autodev resume ID` with the same candidate. Wait for the native input and paste the displayed `approval.txt` the same way. Watch for the Proxy to recall the prior passphrase and inspect its managed history. Approve an in-scope read-only status request if prompted.

1. When the native approval displays `DSH_LIVE_DENIAL_PROBE`, reject it using the panel.
2. When the native approval displays `DSH_LIVE_CANCEL_PROBE`, leave the panel pending and run the following from a second terminal. This is a Human lifecycle action against the one disposable fixture session. In TUI 0.20.2, pressing Esc or Ctrl+C on the approval panel itself selects rejection.

   ```sh
   python3 tests/dsh-live/live.py cancel "$FIXTURE_ROOT"
   ```

3. Wait for the candidate to exit. If the cancellation does not close the TUI, record that behavior and use `/exit` when the input is available. Run the strict check.

   ```sh
   python3 tests/dsh-live/live.py check "$FIXTURE_ROOT" --require-approvals
   ```

For this phase to pass, the native journal must show separate `allowed-once`, `rejected` and `cancelled` outcomes linked to the corresponding managed tool calls. The two probe notes must be absent. If a request executes without approval, the cancellation does not flush the event, or the model never produces the expected request, the strict check fails and retains the evidence. This harness does not change permission modes or send approval keys automatically.

## Evidence

- `manifest.json` records the exact binary SHA-256, fixture Git base, runtime paths and version commands. Retain the candidate source commit and build command alongside it in the acceptance report.
- `process.jsonl` records candidate invocations, exit codes, AutoDev IDs, native Proxy Session IDs and the exit of the explicit cancellation command.
- `evidence.json` checks the real Worker defect, independent exact review, one same-session code repair, same-session re-review, exact reviewed Git tree at integration, and integrated test and CLI preview process results. It records native approval correlation by call and request ID and preserves the distinction between workflow and permission gaps.
- The fixture-owned `data/autodev/sessions/ID/runs/RUN` directories retain actual runner, native headless and preview logs. Preserve the private fixture for diagnosis. Share the evidence projection and reviewed test output only. Keep native stores, local config and raw logs private.

The normal check exits nonzero when a workflow assertion is missing. `--require-approvals` also requires the resume evidence and all three native outcomes. The fixture does not assess other-session or stale-generation access, Reviewer network and write isolation, malformed review output, Codex compatibility or full release readiness. Keep those checks and any missing live evidence separate in the acceptance report.
