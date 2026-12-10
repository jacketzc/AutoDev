// Opt-in test plugin. It routes synthetic scoped invocations through the real
// native executor and approval UI without sending prompts to an account.
import { randomUUID } from 'node:crypto'
import { appendFileSync, readFileSync, renameSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

export const name = 'autodev-dsh-proxy-native-probe'
export const inject = ['agents', 'tools', 'workingDirectory']

export function apply(ctx, { control, output }) {
  const log = (value) => appendFileSync(output, JSON.stringify(value) + '\n', { mode: 0o600 })
  let first = true
  ctx.on('agent/created', ({ agent }) => {
    if (!first) return
    first = false
    setTimeout(async () => {
      async function call(id, args, controller = new AbortController(), target = agent) {
        const signal = controller.signal
        const toolSet = await ctx.tools.resolve({ agent: target, modelSelection: {}, signal })
        log({ event: 'request', id, nativeID: target.id })
        try {
          const response = await ctx.tools.execute({
            agent: target, signal, toolSet,
            calls: [{ type: 'tool-call', id, name: 'autodev_managed', arguments: JSON.stringify({ args }) }],
          })
          const result = response.results[0]?.result
          log({ event: 'result', id, error: result?.isError, content: result?.content })
        } finally {
          toolSet.dispose()
        }
      }
      agent.session.append('turn/start', { turn: 1 })
      try {
        await call('native-status', ['agent', 'status'])
        await call('native-allow', ['session', 'record', '--kind', 'requirement', '--text', 'approved synthetic operation'])
        await call('native-reject', ['session', 'record', '--kind', 'requirement', '--text', 'rejected synthetic operation'])
        const controller = new AbortController()
        const timer = setTimeout(() => controller.abort(), 2500)
        await call('native-cancel', ['session', 'record', '--kind', 'requirement', '--text', 'cancelled synthetic operation'], controller)
        clearTimeout(timer)
        const cwd = agent.session.header.cwd
        agent.session.append('working-directory/change', { cwd: join(cwd, '..') })
        await call('native-wrong-cwd', ['agent', 'status'])
        agent.session.append('working-directory/change', { cwd })
        await call('native-unknown-command', ['desktop', 'grant'])
        const other = await ctx.agents.create({ sessionId: randomUUID(), meta: { cwd } })
        try {
          await call('native-foreign-agent', ['agent', 'status'], new AbortController(), other.agent)
        } finally {
          await other.dispose()
        }
        const path = join(control, 'grant.json')
        const grant = JSON.parse(readFileSync(path, 'utf8'))
        writeFileSync(path + '.probe', JSON.stringify({ ...grant, Generation: 'probe-revoked' }), { mode: 0o600 })
        renameSync(path + '.probe', path)
        await call('native-stale-generation', ['agent', 'status'])
      } catch (error) {
        log({ event: 'probe-error', message: error.message })
      } finally {
        agent.session.append('turn/end', { turn: 1, reason: { kind: 'completed' } })
        log({ event: 'done' })
      }
    }, 2700).unref()
  }, { global: true })
}
