import { spawn } from 'node:child_process'
import { createHash, randomBytes } from 'node:crypto'
import { closeSync, fsyncSync, linkSync, openSync, readFileSync, realpathSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { pathToFileURL } from 'node:url'

export const name = 'autodev-dsh-proxy'
export const inject = ['agents', 'sessions', 'workingDirectory', 'tools', 'approval', 'permissionPresets', 'sandboxPolicy', 'systemPrompt', 'sessionTitle']

const toolName = 'autodev_managed'
const commands = {
  repo: { add: true, list: false },
  agent: { status: false, result: false, wait: false, start: true, resume: true, capture: true, stop: true },
  git: { integrate: true },
  preview: { status: false, start: true, stop: true, restart: true },
  session: { record: true, round: true },
}

const help = `Pass each CLI argument as a separate string. Use run IDs from actual tool responses.
List session repositories: ["repo","list"]. Attach an authorized repository: ["repo","add","PATH"]. When the session has no initial repository or has multiple repositories, specify --repo ID_OR_PATH for a new Worker, standalone review, preview start, or --commit record when a task or run does not identify the repository. The initial repository, when present, is primary.
Choose --model and --effort separately for each start using the configured route, user choices and task risk. Resume inherits omitted settings. Use --backend-defaults on start only for requested defaults or unverifiable options.
Start implementation: ["agent","start","worker","--task","feature","--model","MODEL","--effort","LEVEL","--prompt","Implement the feature and run its tests."]
Wait and inspect: ["agent","wait","--timeout","60s","WORKER_RUN"]. Use ["agent","status"] for active runs and latest handoffs. ResumeRun points to an earlier resumable run. Use ["agent","result","WORKER_RUN"] for full details and logs. The local CLI command autodev status SESSION_ID lists older run IDs under executions.
If Git writes are refused, inspect the worktree and hand off explicit paths: ["agent","capture","WORKER_RUN","--commit-message","Implement feature","--","path/to/file"].
Review the exact result: ["agent","start","reviewer","--for","WORKER_RUN","--model","MODEL","--effort","LEVEL","--prompt","Review the requirement and the exact change."]
Repair and re-review: ["agent","resume","WORKER_RUN","--fix","--prompt","Current defect and related regression evidence"] and ["agent","resume","REVIEWER_RUN","--for","CORRECTED_WORKER_RUN","--prompt","Open findings and relevant evidence"].
For an inactive runtime interruption, resume with the same Worker request and omit --fix and --remedy.
Integrate: ["git","integrate","--from","WORKER_RUN","--review","REVIEWER_RUN"].
Run project checks or a preview: ["preview","start","--source","--","COMMAND","ARG"], then ["preview","status","PREVIEW_RUN"].
When a session note is needed, use ["session","record","--kind","KIND","--text","TEXT"]. Kinds: requirement, disposition, acceptance, delivery, pause, complete. Acceptance and delivery require --commit COMMIT and explicit Human authorization of the exact scope.
Reserve the idle Worker worktree for direct Proxy repair: ["session","round","--task","NAME"]. After committing the repair with native Git, record it: ["agent","capture","WORKER_RUN","--proxy-repair"]. Use the returned run for exact independent review. Release an abandoned reservation with ["session","round","--task","NAME","--cancel"].
Inspect cleanup with ["clean"], remove eligible worktrees with ["clean","--apply"], or run ["forceclean"] for this session only when Human explicitly requests forced cleanup.
Other commands: agent status RUN, agent stop RUN, preview stop RUN, preview restart RUN.
Read-only help, status, wait, and result ordinarily need no approval. workspace-write asks for each mutation. In danger-full-access coordinate the requested work autonomously, including Worker and Reviewer runs.`

function helpRequest(args) {
  return Array.isArray(args) && (
    (args.length === 1 && (args[0] === 'help' || args[0] === '--help')) ||
    (args.length === 3 && args[0] === 'agent' && args[1] === 'start' && args[2] === '--help')
  )
}

function requiresApproval(args) {
  if (helpRequest(args)) return false
  if (!Array.isArray(args) || args.length > 256 ||
      args.some(value => typeof value !== 'string' || value.includes('\0')) ||
      Buffer.byteLength(JSON.stringify(args)) > 96 * 1024) return undefined
  if (args[0] === 'clean') {
    if (args.length === 1) return false
    if (args.length === 2 && args[1] === '--apply') return true
    return undefined
  }
  if (args[0] === 'forceclean' && args.length === 1) return true
  if (!Object.hasOwn(commands, args[0]) || !Object.hasOwn(commands[args[0]], args[1])) return undefined
  return commands[args[0]][args[1]]
}

function readJSON(path) {
  return JSON.parse(readFileSync(path, 'utf8'))
}

function publishJSON(path, value, exclusive = false) {
  const temporary = join(dirname(path), `.write-${randomBytes(16).toString('hex')}`)
  const fd = openSync(temporary, 'wx', 0o600)
  try {
    try {
      writeFileSync(fd, `${JSON.stringify(value)}\n`)
      fsyncSync(fd)
    } finally {
      closeSync(fd)
    }
    if (exclusive) linkSync(temporary, path)
    else renameSync(temporary, path)
  } finally {
    rmSync(temporary, { force: true })
  }
}

export async function apply(ctx, config) {
  const { defineTool } = await import(pathToFileURL(config.toolsModule).href)
  const { control, generation } = config
  const grantPath = join(control, 'grant.json')
  const bindingPath = join(control, 'binding.json')
  const grant = readJSON(grantPath)
  if (grant.Generation !== generation || !/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$/.test(generation)) {
    throw new Error('AutoDev DSH Proxy launch generation changed')
  }
  const current = () => {
    try {
      const value = readJSON(grantPath)
      return value.Generation === generation && value.SessionID === grant.SessionID && value.Tree === grant.Tree &&
        value.ExpectedID === grant.ExpectedID && value.Bin === grant.Bin
    } catch {
      return false
    }
  }
  let attempted = false
  let bound
  let unregister
  let revoked = false
  const active = new Set()
  const asked = new WeakMap()
  const admitted = new WeakMap()

  function permission(session) {
    const policy = ctx.approval.effectivePolicy(session)
    if (policy === 'ask') return 'ask'
    // A custom never policy rejects asks. Only the actual full-access
    // preset with both native settings in effect removes our prompt.
    if (policy === 'never' && ctx.permissionPresets.current(session) === 'danger-full-access' &&
        ctx.sandboxPolicy.resolve({ session }).mode === 'danger-full-access') return 'full'
    throw new Error(`Unsupported AutoDev DSH approval policy (${policy}). Use /permission workspace-write or run autodev resume --recover ${grant.SessionID}.`)
  }

  function checkDecision(exec, decision, args) {
    if (!decision || decision.args !== JSON.stringify(args)) return 'Missing native pre-execute approval for these AutoDev arguments'
    if (decision.permission !== permission(exec.agent.session)) return 'DSH permission changed. Retry the AutoDev operation.'
  }

  function checkAgent(agent) {
    if (!agent || ctx.agents.get(agent.id) !== agent || ctx.sessions.get(agent.id) !== agent.session ||
        agent.session.header.id !== agent.id || agent.session.header.origin === 'subagent' ||
        agent.session.header.delegationDepth > 0) return false
    try {
      return realpathSync(process.cwd()) === grant.Tree && realpathSync(agent.session.header.cwd) === grant.Tree &&
        realpathSync(ctx.workingDirectory.get(agent.session)) === grant.Tree
    } catch {
      return false
    }
  }

  function denyExecution(exec) {
    if (revoked || !bound || exec.agent !== bound || exec.parent !== undefined || !checkAgent(exec.agent)) {
      return 'AutoDev managed operation requires the bound native Proxy and worktree'
    }
    if (!current()) return 'AutoDev DSH Proxy generation has expired'
    if (exec.signal.aborted) return 'AutoDev managed operation was cancelled'
    const binding = readJSON(bindingPath)
    if (binding.Generation !== generation || binding.NativeID !== bound.id || binding.Tree !== grant.Tree) {
      return 'AutoDev DSH Proxy binding has changed'
    }
    if (requiresApproval(exec.arguments?.args) === undefined) return 'Unsupported AutoDev managed arguments. Call with args ["help"] for syntax.'
    return undefined
  }

  function revoke() {
    revoked = true
    unregister?.()
    unregister = undefined
    for (const cancel of active) cancel()
  }

  const definition = defineTool({
    name: toolName,
    description: 'Coordinate independent development and review in AutoDev. For a complete feature, new application, or complex refactor, start a Worker and review the exact result before integration. Simple low-risk edits can be done directly. Call with args ["help"] for syntax. Choose --model and --effort for each Worker and Reviewer by task difficulty and risk.',
    parameters: {
      args: { type: 'array', required: true, items: { type: 'string' }, description: 'One CLI argument per array entry, starting with the AutoDev command. Do not include an executable.' },
    },
    output: { schema: { type: 'string' }, render: (_args, value) => [{ type: 'text', text: value }] },
    timeoutMs: 16 * 60 * 1000,
    async execute({ args }, exec) {
      const denial = denyExecution(exec)
      if (denial) throw new Error(denial)
      const decision = admitted.get(exec)
      admitted.delete(exec)
      const reason = checkDecision(exec, decision, args)
      if (reason) throw new Error(reason)
      if (helpRequest(args)) return help
      exec.signal.throwIfAborted()
      const ticket = randomBytes(24).toString('hex')
      const nonce = randomBytes(32).toString('hex')
      const admission = join(control, 'admissions', `${ticket}.json`)
      publishJSON(admission, {
        Digest: createHash('sha256').update(nonce).digest('hex'),
        Generation: generation,
        NativeID: exec.agent.id,
        Tree: grant.Tree,
        Args: args,
        Unattended: decision.permission === 'full' && requiresApproval(args),
        Expires: Date.now() + 15000,
      }, true)
      let cancel
      try {
        return await new Promise((resolve, reject) => {
          const child = spawn(grant.Bin, ['_dsh', grant.SessionID, generation, exec.agent.id, ...args], {
            cwd: grant.Tree, env: grant.Env, stdio: ['pipe', 'pipe', 'pipe'],
          })
          let output = ''
          let timer
          const capture = data => { output = (output + data).slice(-64000) }
          cancel = () => {
            if (timer) return
            child.kill('SIGTERM')
            timer = setTimeout(() => child.kill('SIGKILL'), 2000)
            timer.unref()
          }
          active.add(cancel)
          exec.signal.addEventListener('abort', cancel, { once: true })
          child.stdout.on('data', capture)
          child.stderr.on('data', capture)
          child.stdin.on('error', () => {})
          child.on('error', reject)
          child.on('close', (code, signal) => {
            clearTimeout(timer)
            if (code === 0 && !exec.signal.aborted && !revoked) resolve(output)
            else reject(new Error(`AutoDev operation failed (${code ?? signal}): ${output}`))
          })
          child.stdin.end(`${JSON.stringify({ Ticket: ticket, Nonce: nonce })}\n`)
          if (exec.signal.aborted || revoked) cancel()
        })
      } finally {
        if (cancel) {
          exec.signal.removeEventListener('abort', cancel)
          active.delete(cancel)
        }
        rmSync(admission, { force: true })
      }
    },
  })

  ctx.on('tools/pre-execute', async (exec, next) => {
    if (exec.name !== toolName) return next()
    let reason = denyExecution(exec)
    if (reason) return { kind: 'deny', reason }
    const args = exec.arguments.args
    const decision = { args: JSON.stringify(args), permission: permission(exec.agent.session) }
    const preceding = await next()
    if (preceding.kind === 'deny' || preceding.kind === 'cancel') return preceding
    reason = denyExecution(exec) || checkDecision(exec, decision, exec.arguments.args)
    if (reason) return { kind: 'deny', reason }
    asked.set(exec, decision)
    if (!requiresApproval(args) || decision.permission === 'full') return preceding
    const [command, operation] = args
    return { kind: 'ask', reason: `Allow the bound AutoDev Proxy to run ${[command, operation].filter(Boolean).join(' ')} once? Review this tool call's arguments before approving.` }
  }, { global: true })

  ctx.tools.guard(exec => {
    if (exec.name !== toolName) {
      if (bound && exec.agent === bound && /^(subagent(?:_|$)|agent_team(?:_|$)|workflow(?:_|$)|run_code$)/.test(exec.name)) {
        return 'Native delegation and code-mode tools are unavailable in the managed AutoDev Proxy'
      }
      return undefined
    }
    const denial = denyExecution(exec)
    if (denial) return denial
    const decision = asked.get(exec)
    asked.delete(exec)
    const reason = checkDecision(exec, decision, exec.arguments.args)
    if (reason) return reason
    admitted.set(exec, decision)
    return undefined
  })

  ctx.on('agent/created', async ({ agent, source, signal }) => {
    if (attempted || revoked) return
    attempted = true
    if (!current() || !checkAgent(agent) || !['startup', 'resume'].includes(source) ||
        (grant.ExpectedID ? agent.id !== grant.ExpectedID || source !== 'resume' : source !== 'startup')) {
      throw new Error('AutoDev DSH Proxy native startup identity does not match this launch')
    }
    permission(agent.session)
    const used = join(control, `used-${generation}`)
    try {
      closeSync(openSync(used, 'wx', 0o600))
    } catch (error) {
      if (error.code !== 'EEXIST') throw error
      throw new Error('AutoDev DSH Proxy generation was already consumed. Resume through AutoDev.')
    }
    if (source === 'startup') ctx.sessionTitle.rename(agent.session, `AutoDev ${grant.SessionID}`)
    if (!await ctx.sessions.flush(agent.session) || !current() || revoked || !checkAgent(agent)) {
      throw new Error('AutoDev DSH Proxy could not flush and bind the native session')
    }
    signal?.throwIfAborted()
    permission(agent.session)
    bound = agent
    const disposeRole = agent.ctx.systemPrompt.section({
      name: 'autodev:proxy-role',
      order: agent.ctx.systemPrompt.getSectionOrder('DEPLOYMENT_PERSONA_SUFFIX'),
      text: facts => facts.agent === agent ? config.instructions : '',
      interpolate: false,
    })
    const disposeTool = agent.ctx.tools.register(definition, { when: facts => facts.agent === bound && !revoked })
    unregister = () => {
      disposeTool()
      disposeRole()
    }
    publishJSON(bindingPath, { Generation: generation, NativeID: agent.id, Tree: grant.Tree })
  }, { global: true })

  ctx.on('agent/disposed', ({ agent }) => { if (agent === bound) revoke() }, { global: true })
  ctx.effect(() => revoke)
}
