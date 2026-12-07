// @vitest-environment node
/* eslint-env node */
import { afterEach, describe, expect, it } from 'vitest'
import { createHash } from 'node:crypto'
import { mkdtemp, mkdir, readFile, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { JSDOM } from 'jsdom'
import { buildWorkbench, replacePurify } from '../../../deploy/zhijing/build-workbench-security.mjs'

const repository = resolve(dirname(fileURLToPath(import.meta.url)), '../../..')
const directories = []
const digest = (value) => createHash('sha256').update(value).digest('hex')
const misc = `export const existing = value => value + 1;
/*! @license DOMPurify 3.4.17 */
function oldPurify() { return {version: '3.4.17'} }
const purifier = oldPurify();
export {purifier as p};`

afterEach(async () => {
  for (const directory of directories.splice(0)) {
    if (!directory.startsWith(join(tmpdir(), 'zhijing-workbench-test-'))) throw new Error('Unexpected fixture path')
    await rm(directory, { recursive: true, force: true })
  }
})

async function fixture() {
  const directory = await mkdtemp(join(tmpdir(), 'zhijing-workbench-test-'))
  directories.push(directory)
  const baseline = join(directory, 'baseline')
  const output = join(directory, 'output')
  await mkdir(join(baseline, 'app-assets/fonts'), { recursive: true })
  const profile = JSON.parse(await readFile(join(repository, 'deploy/zhijing/workbench-baseline.json'), 'utf8'))
  profile.vue = 'vendor-vue.js'
  profile.i18n = 'vendor-i18n.js'
  profile.misc = 'vendor-misc.js'
  const vue = `export {${Object.entries(profile.vueExports).map(([name, alias]) => `${name} as ${alias}`).join(',')}} from '${pathToFileURL(join(repository, 'frontend/node_modules/vue/dist/vue.runtime.esm-bundler.js')).href}';`
  const index = '<html><head><script type="module" src="/app-assets/main.js"></script><script src="/app-assets/session-heal.js"></script><link rel="modulepreload" href="/app-assets/vendor-i18n.js"><link rel="stylesheet" href="/app-assets/site.css"></head><body><div id="app"></div></body></html>'
  const files = {
    'main.js': `import './vendor-misc.js'; import './vendor-vue.js'; export const prefix='/app-assets/'; export const preloads=['app-assets/settings.js','app-assets/site.css']; export const settings=()=>import('./settings.js');`,
    'settings.js': 'export const unchangedSettings=true;',
    'vendor-vue.js': vue,
    'vendor-misc.js': misc,
    'vendor-i18n.js': '/*! vue-i18n v11.4.16 */ export const c=null,u=null;',
    'unused-vulnerable.js': '/*! DOMPurify 2.0.0 */',
    'site.css': 'body {font-family: ExistingFont; color: #102030}',
    'session-heal.js': 'window.existingSessionRecovery = true;',
    'logo.svg': '<svg><title>Existing asset logo</title></svg>',
    'fonts/existing.woff2': Buffer.from([0, 5, 9, 255]),
  }
  await writeFile(join(baseline, 'index.html'), index)
  await writeFile(join(baseline, 'logo.svg'), '<svg><title>Different root logo</title></svg>')
  for (const [name, source] of Object.entries(files)) await writeFile(join(baseline, 'app-assets', name), source)
  profile.hashes = Object.fromEntries([profile.vue, profile.i18n, profile.misc].map((name) => [name, digest(files[name])]))
  return { baseline, output, profile, files, index }
}

describe('custom workbench security delivery', () => {
  it('preserves custom assets, builds safe vendors against existing Vue and versions all entry URLs', async () => {
    const item = await fixture()
    const manifest = await buildWorkbench({ ...item, release: 'test-release' })
    const assets = join(item.output, 'app-assets/releases/test-release')
    expect(manifest.versions).toEqual({ dompurify: '3.5.1', 'vue-i18n': '11.4.25' })
    expect(await readFile(join(item.output, 'index.html'), 'utf8')).toBe(item.index.replaceAll('/app-assets/', '/app-assets/releases/test-release/'))
    for (const name of ['site.css', 'session-heal.js', 'fonts/existing.woff2', 'settings.js', 'vendor-vue.js', 'logo.svg']) {
      expect(await readFile(join(assets, name))).toEqual(Buffer.from(item.files[name]))
      expect(manifest.files[name].before).toBe(manifest.files[name].after)
    }
    expect(await readFile(join(assets, 'main.js'), 'utf8')).toContain('/app-assets/releases/test-release/')
    expect(await readFile(join(assets, 'main.js'), 'utf8')).toContain('"app-assets/releases/test-release/settings.js"')
    expect(await readFile(join(assets, 'main.js'), 'utf8')).toContain('"app-assets/releases/test-release/site.css"')
    expect(await readFile(join(assets, 'vendor-misc.js'), 'utf8')).toContain('export const existing = value => value + 1;')
    expect(await readFile(join(assets, 'vendor-misc.js'), 'utf8')).not.toContain('3.4.17')
    await expect(readFile(join(assets, 'unused-vulnerable.js'))).rejects.toThrow()
    await expect(readFile(join(item.output, 'logo.svg'))).rejects.toThrow()

    const { default: createPurifier } = await import(/* @vite-ignore */ pathToFileURL(join(assets, 'vendor-dompurify-secure.js')).href)
    const dom = new JSDOM('')
    const purifier = createPurifier(dom.window)
    expect(purifier.version).toBe('3.5.1')
    expect(purifier.sanitize('<p>safe</p><img src="x" onerror="alert(1)"><svg onload="alert(1)"></svg>')).toBe('<p>safe</p><img src="x"><svg></svg>')
    dom.window.close()
    const { c: createI18n } = await import(/* @vite-ignore */ pathToFileURL(join(assets, 'vendor-i18n.js')).href)
    const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': { ready: '工作台已就绪' } } })
    expect(i18n.global.t('ready')).toBe('工作台已就绪')
    i18n.dispose()
  }, 30000)

  it('rejects an unknown vendor before producing an entry', async () => {
    const item = await fixture()
    await writeFile(join(item.baseline, 'app-assets/vendor-vue.js'), 'export const changed=true;')
    await expect(buildWorkbench({ ...item, release: 'test' })).rejects.toThrow('Unrecognized baseline')
    await expect(readFile(join(item.output, 'index.html'))).rejects.toThrow()
  })

  it('rejects unsafe output and release paths', async () => {
    const item = await fixture()
    await expect(buildWorkbench({ ...item, output: item.baseline, release: 'test' })).rejects.toThrow('outside the baseline')
    await expect(buildWorkbench({ ...item, release: '../escape' })).rejects.toThrow('Invalid workbench release')
  })

  it('rejects a missing lazy module before publishing the entry', async () => {
    const item = await fixture()
    await writeFile(join(item.baseline, 'app-assets/main.js'), "import './vendor-misc.js'; import('./missing.js');")
    await expect(buildWorkbench({ ...item, release: 'test' })).rejects.toThrow('Missing workbench import')
    await expect(readFile(join(item.output, 'index.html'))).rejects.toThrow()
  })

  it('rejects a dependency on a removed library internal', () => {
    expect(() => replacePurify(misc + '\nexport {oldPurify as leaked};', 'p')).toThrow('Application references')
  })
})
