import { closeSync, constants, fstatSync, openSync } from 'node:fs'
import { pathToFileURL } from 'node:url'

export const name = 'autodev-dsh-credential-reference'

export async function apply(ctx, config) {
  const { LocalCredentialProvider } = await import(pathToFileURL(config.module).href)
  const fd = openSync(config.path, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK)
  const stat = fstatSync(fd)
  if (!stat.isFile() || stat.uid !== process.getuid() || (stat.mode & 0o077) !== 0) {
    closeSync(fd)
    throw new Error('AutoDev requires an owner-only regular DSH credential reference')
  }
  ctx.effect(() => () => closeSync(fd))
  // The native provider reads the referenced inode normally. Its lock files,
  // migration, and atomic replacements cannot create entries in procfs.
  ctx.plugin(LocalCredentialProvider, { path: `/proc/self/fd/${fd}`, watch: false })
}
