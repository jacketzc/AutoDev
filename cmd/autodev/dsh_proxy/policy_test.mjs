// Exercise the embedded plugin's actual hooks with a disposable DSH host.
import assert from 'node:assert/strict'
import { existsSync, mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { apply } from './proxy.mjs'

process.chdir(process.argv[2])
const tree = process.cwd()
const toolsModule = join(tree, 'tools.mjs')
writeFileSync(toolsModule, 'export const defineTool = tool => tool')
writeFileSync('_dsh', `
  const fs = require('node:fs')
  const { Ticket } = JSON.parse(fs.readFileSync(0, 'utf8'))
  const file = process.argv[2] + '/admissions/' + Ticket + '.json'
  const ticket = JSON.parse(fs.readFileSync(file))
  console.log(ticket.Unattended)
`)

async function host(id, policy, preset = 'workspace-write', sandbox = preset, resume = false) {
  const control = join(tree, id)
  mkdirSync(join(control, 'admissions'), { recursive: true })
  const grant = {
    SessionID: id, Generation: id, Tree: tree, Bin: process.execPath, Env: {},
    ExpectedID: resume ? id : '',
  }
  writeFileSync(join(control, 'grant.json'), JSON.stringify(grant))
  const events = {}
  const agent = { id, session: { header: { id, cwd: tree } } }
  const ctx = {
    agents: { get: () => agent }, sessions: { get: () => agent.session, flush: () => true },
    workingDirectory: { get: () => tree }, sessionTitle: { rename() {} },
    approval: { effectivePolicy: session => { assert.equal(session, agent.session); return policy } },
    permissionPresets: { current: session => { assert.equal(session, agent.session); return preset } },
    sandboxPolicy: { resolve: ({ session }) => { assert.equal(session, agent.session); return { mode: sandbox } } },
    systemPrompt: { section() {}, getSectionOrder() {} },
    tools: { guard(fn) { events.guard = fn }, register(tool) { events.tool = tool } },
    on(name, fn) { events[name] = fn }, effect() {},
  }
  agent.ctx = ctx
  await apply(ctx, { control, generation: id, toolsModule })
  return {
    events,
    bind: () => events['agent/created']({ agent, source: resume ? 'resume' : 'startup' }),
    select(name) {
      preset = sandbox = name
      policy = name === 'danger-full-access' ? 'never' : 'ask'
    },
    call: (task = 'demo') => ({
      name: 'autodev_managed', agent, signal: new AbortController().signal,
      arguments: { args: ['agent', 'start', 'worker', '--task', task, '--prompt', 'work'] },
    }),
    gate: (exec, kind = 'allow') => events['tools/pre-execute'](exec, async () => ({ kind })),
  }
}

const full = 'danger-full-access'
const normal = 'workspace-write'
for (const [id, policy, preset, sandbox] of [
  ['custom', 'never', 'custom', full],
  ['never', 'never', normal, normal],
  ['mismatch', 'never', full, normal],
  ['missing', undefined, full, full],
  ['unknown', 'other', full, full],
]) {
  const h = await host(id, policy, preset, sandbox, true)
  await assert.rejects(h.bind(), /\/permission workspace-write/)
  assert.equal(existsSync(join(tree, id, 'binding.json')), false)
  assert.equal(h.events.tool, undefined)
}

async function execute(h, exec, gate, unattended) {
  assert.equal((await h.gate(exec)).kind, gate)
  assert.equal(h.events.guard(exec), undefined)
  assert.equal((await h.events.tool.execute(exec.arguments, exec)).trim(), String(unattended))
  await assert.rejects(h.events.tool.execute(exec.arguments, exec), /Missing native/)
}

const h = await host('launch', 'ask')
await h.bind()
await execute(h, h.call(), 'ask', false)
h.select(full)
for (const kind of ['ask', 'deny', 'cancel']) assert.equal((await h.gate(h.call(), kind)).kind, kind)
await execute(h, h.call('chosen-by-proxy'), 'allow', true)
for (const args of [
  ['agent', 'start', 'reviewer', '--for', 'run', '--prompt', 'review'],
  ['agent', 'resume', 'run', '--fix', '--prompt', 'repair'],
  ['agent', 'capture', 'run'], ['git', 'integrate', '--from', 'run', '--review', 'review'],
  ['preview', 'start', '--source', '--', 'go', 'test', './...'],
]) {
  const exec = h.call()
  exec.arguments.args = args
  await execute(h, exec, 'allow', true)
}
const status = h.call()
status.arguments.args = ['agent', 'status']
await execute(h, status, 'allow', false)
const changed = h.call()
await h.gate(changed)
changed.arguments.args[4] = 'other'
assert.match(h.events.guard(changed), /Missing native/)
const pending = h.call()
await h.gate(pending)
const admitted = h.call()
await h.gate(admitted)
assert.equal(h.events.guard(admitted), undefined)
h.select(normal)
assert.match(h.events.guard(pending), /permission changed/)
await assert.rejects(h.events.tool.execute(admitted.arguments, admitted), /permission changed/)
assert.equal((await h.gate(h.call())).kind, 'ask')
const switched = await h.events['tools/pre-execute'](h.call(), async () => {
  h.select(full)
  return { kind: 'allow' }
})
assert.equal(switched.kind, 'deny')
const resumed = await host('resume', 'never', full, full, true)
await resumed.bind()
await execute(resumed, resumed.call(), 'allow', true)
