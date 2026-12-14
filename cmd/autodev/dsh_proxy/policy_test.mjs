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
  if (ticket.ScopeMode === 'check') console.log(ticket.Args[4] === 'demo' ? 'scoped' : 'ask')
  else console.log(ticket.ScopeMode)
`)

async function host(id, policy, tasks = [], resume = false) {
  const control = join(tree, id)
  mkdirSync(join(control, 'admissions'), { recursive: true })
  const grant = {
    SessionID: id, Generation: id, Tree: tree, Bin: process.execPath, Env: {},
    ExpectedID: resume ? id : '', Scope: { Tasks: tasks },
  }
  writeFileSync(join(control, 'grant.json'), JSON.stringify(grant))
  const events = {}
  const agent = { id, session: { header: { id, cwd: tree } } }
  const ctx = {
    agents: { get: () => agent }, sessions: { get: () => agent.session, flush: () => true },
    workingDirectory: { get: () => tree }, sessionTitle: { rename() {} },
    approval: { effectivePolicy: session => { assert.equal(session, agent.session); return policy } },
    systemPrompt: { section() {}, getSectionOrder() {} },
    tools: { guard(fn) { events.guard = fn }, register(tool) { events.tool = tool } },
    on(name, fn) { events[name] = fn }, effect() {},
  }
  agent.ctx = ctx
  await apply(ctx, { control, generation: id, toolsModule })
  return {
    events,
    bind: () => events['agent/created']({ agent, source: resume ? 'resume' : 'startup' }),
    setPolicy(value) { policy = value },
    call: (task = 'demo') => ({
      name: 'autodev_managed', agent, signal: new AbortController().signal,
      arguments: { args: ['agent', 'start', 'worker', '--task', task, '--prompt', 'work'] },
    }),
    gate: (exec, kind = 'allow') => events['tools/pre-execute'](exec, async () => ({ kind })),
  }
}

for (const [id, policy] of [['never', 'never'], ['missing', undefined], ['unknown', 'other']]) {
  const h = await host(id, policy, ['demo'], id === 'never')
  await assert.rejects(h.bind(), /approval=ask.*\/permission workspace-write/)
  assert.equal(existsSync(join(tree, id, 'binding.json')), false)
  assert.equal(h.events.tool, undefined)
}

const standard = await host('standard', 'ask')
await standard.bind()
assert.equal((await standard.gate(standard.call())).kind, 'ask')
const h = await host('launch', 'ask', ['demo'])
await h.bind()
for (const kind of ['ask', 'deny', 'cancel']) assert.equal((await h.gate(h.call(), kind)).kind, kind)
assert.equal((await h.gate(h.call('other'))).kind, 'ask')
const exec = h.call()
assert.equal((await h.gate(exec)).kind, 'allow')
assert.equal(h.events.guard(exec), undefined)
assert.equal((await h.events.tool.execute(exec.arguments, exec)).trim(), 'run')
await assert.rejects(h.events.tool.execute(exec.arguments, exec), /Missing native/)
const changed = h.call()
await h.gate(changed)
changed.arguments.args[4] = 'other'
assert.match(h.events.guard(changed), /Missing native/)
const pending = h.call()
await h.gate(pending)
h.setPolicy('never')
assert.match(h.events.guard(pending), /workspace-write/)
const denied = await h.gate(h.call())
assert.equal(denied.kind, 'deny')
assert.match(denied.reason, /workspace-write/)
