import { createHash } from 'node:crypto'
import { createRequire } from 'node:module'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { mkdir, readFile, readdir, writeFile, copyFile } from 'node:fs/promises'

const repository = resolve(dirname(fileURLToPath(import.meta.url)), '../..')
const requireFrontend = createRequire(join(repository, 'frontend/package.json'))
const ts = requireFrontend('typescript')
const { build } = await import(pathToFileURL(requireFrontend.resolve('vite')).href)
const sha256 = (bytes) => createHash('sha256').update(bytes).digest('hex')

function parseJavaScript(source, name = 'workbench.mjs') {
  const file = ts.createSourceFile(name, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.JS)
  if (file.parseDiagnostics.length) throw new Error(`Invalid JavaScript in ${name}`)
  return file
}

export function replacePurify(source, exportedName) {
  const file = parseJavaScript(source)
  const marker = source.indexOf('@license DOMPurify 3.4.17')
  if (marker < 0) throw new Error('Expected DOMPurify library is missing')
  const exported = file.statements.filter(ts.isExportDeclaration)
    .flatMap((statement) => statement.exportClause?.elements || [])
    .find((element) => element.name.text === exportedName)
  if (!exported) throw new Error('DOMPurify export is missing')
  const binding = exported.propertyName || exported.name
  const first = file.statements.find((statement) => statement.pos <= marker && statement.getStart(file) > marker)
  const last = file.statements.find((statement) => ts.isVariableStatement(statement) &&
    statement.declarationList.declarations.some((declaration) => declaration.name.getText(file) === binding.text))
  if (!first || !last || last.pos < first.pos) throw new Error('Cannot isolate DOMPurify library')

  // Resolve references by symbol, so locally shadowed minified names do not
  // disguise a dependency from application code into the removed library.
  const host = ts.createCompilerHost({ allowJs: true, noLib: true })
  host.getSourceFile = (name) => name === file.fileName ? file : undefined
  const checker = ts.createProgram([file.fileName], { allowJs: true, noLib: true }, host).getTypeChecker()
  const removed = new Set()
  for (const statement of file.statements) {
    if (statement.pos < first.pos || statement.end > last.end) continue
    const names = ts.isFunctionDeclaration(statement) ? [statement.name] :
      ts.isVariableStatement(statement) ? statement.declarationList.declarations.map((declaration) => declaration.name) : []
    for (const name of names) if (name && ts.isIdentifier(name) && name.text !== binding.text) {
      removed.add(checker.getSymbolAtLocation(name))
    }
  }
  function inspect(node) {
    if (node.pos >= first.pos && node.end <= last.end) return
    if (ts.isIdentifier(node) && removed.has(checker.getSymbolAtLocation(node))) {
      throw new Error(`Application references a DOMPurify internal binding ${node.text}`)
    }
    ts.forEachChild(node, inspect)
  }
  inspect(file)
  const replacement = `\nimport ${binding.text} from './vendor-dompurify-secure.js';\n`
  return source.slice(0, first.pos) + replacement + source.slice(last.end)
}

function rewriteAssetPaths(source, prefix) {
  const file = parseJavaScript(source)
  const edits = []
  function inspect(node) {
    if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) {
      const assetPrefix = node.text.startsWith('/app-assets/') ? '/app-assets/' :
        node.text.startsWith('app-assets/') ? 'app-assets/' : ''
      if (assetPrefix) {
        const targetPrefix = assetPrefix.startsWith('/') ? prefix : prefix.slice(1)
        edits.push([node.getStart(file), node.end, JSON.stringify(targetPrefix + node.text.slice(assetPrefix.length))])
      }
    }
    ts.forEachChild(node, inspect)
  }
  inspect(file)
  for (const [start, end, text] of edits.sort((left, right) => right[0] - left[0])) {
    source = source.slice(0, start) + text + source.slice(end)
  }
  return source
}

async function filesUnder(directory, relative = '') {
  const result = []
  for (const entry of await readdir(join(directory, relative), { withFileTypes: true })) {
    const name = relative ? `${relative}/${entry.name}` : entry.name
    if (entry.isSymbolicLink()) throw new Error(`Symlink in workbench assets ${name}`)
    if (entry.isDirectory()) result.push(...await filesUnder(directory, name))
    else if (entry.isFile()) result.push(name)
  }
  return result.sort()
}

async function buildVendor(entry, vueProfile, licensePath) {
  const vueShim = Object.entries(vueProfile.vueExports)
    .map(([name, alias]) => `${alias} as ${name}`).join(',')
  const result = await build({
    configFile: false,
    root: join(repository, 'frontend'),
    logLevel: 'error',
    plugins: [{
      name: 'existing-workbench-vue',
      resolveId(name) {
        if (name === 'workbench-entry') return '\0workbench-entry'
        if (name === 'vue') return '\0workbench-vue'
        if (name === 'vue-i18n') return requireFrontend.resolve('vue-i18n/dist/vue-i18n.runtime.mjs')
        if (name === 'existing-vue') return { id: `./${vueProfile.vue}`, external: true }
      },
      load(name) {
        if (name === '\0workbench-entry') return entry
        if (name === '\0workbench-vue') return `export {${vueShim}} from 'existing-vue'`
      },
    }],
    esbuild: { legalComments: 'inline' },
    build: {
      write: false,
      minify: 'esbuild',
      target: 'es2020',
      rollupOptions: {
        input: 'workbench-entry',
        preserveEntrySignatures: 'strict',
        output: { format: 'es', inlineDynamicImports: true },
      },
    },
  })
  const chunks = result.output.filter((item) => item.type === 'chunk')
  if (chunks.length !== 1) throw new Error('Vendor build did not produce exactly one module')
  parseJavaScript(chunks[0].code)
  const source = await readFile(licensePath, 'utf8')
  const license = source.match(/^\/\*![\s\S]*?\*\//)?.[0]
  if (!license) throw new Error('Vendor source license is missing')
  return license + '\n' + chunks[0].code
}

export async function buildWorkbench({ baseline, output, release, profile }) {
  if (!/^[a-zA-Z0-9][a-zA-Z0-9._-]{0,99}$/.test(release)) throw new Error('Invalid workbench release identifier')
  baseline = resolve(baseline)
  output = resolve(output)
  if (output === baseline || output.startsWith(baseline + '/') || output.startsWith(baseline + '\\')) {
    throw new Error('Output must be outside the baseline')
  }
  if (!profile) profile = JSON.parse(await readFile(new URL('./workbench-baseline.json', import.meta.url), 'utf8'))
  const index = await readFile(join(baseline, 'index.html'), 'utf8')
  const assets = join(baseline, 'app-assets')
  for (const [name, expected] of Object.entries(profile.hashes)) {
    if (sha256(await readFile(join(assets, name))) !== expected) throw new Error(`Unrecognized baseline ${name}`)
  }
  const versions = {}
  for (const [name, expected] of Object.entries({ dompurify: '3.5.1', 'vue-i18n': '11.4.25' })) {
    const installed = JSON.parse(await readFile(join(repository, 'frontend/node_modules', name, 'package.json'), 'utf8')).version
    if (installed !== expected) throw new Error(`Unexpected ${name} version ${installed}`)
    versions[name] = installed
  }
  const prefix = `/app-assets/releases/${release}/`
  const destination = join(output, 'app-assets/releases', release)
  const names = await filesUnder(assets)
  const known = new Set(names)
  const roots = [...index.matchAll(/(?:src|href)=["']\/app-assets\/([^"']+)["']/g)]
    .map((match) => match[1]).filter((name) => name.endsWith('.js'))
  if (!roots.length || !index.includes(`/app-assets/${profile.i18n}`)) throw new Error('Unexpected workbench entry')
  const reachable = new Set()
  async function visit(name) {
    if (reachable.has(name)) return
    if (!known.has(name)) throw new Error(`Missing workbench module ${name}`)
    reachable.add(name)
    const source = await readFile(join(assets, name), 'utf8')
    const dependencies = new Set()
    function inspect(node) {
      const module = ts.isImportDeclaration(node) || ts.isExportDeclaration(node) ? node.moduleSpecifier :
        ts.isCallExpression(node) && node.expression.kind === ts.SyntaxKind.ImportKeyword ? node.arguments[0] : undefined
      if (module && ts.isStringLiteral(module) && module.text.startsWith('./') && module.text.endsWith('.js') &&
        !known.has(module.text.slice(2))) {
        throw new Error(`Missing workbench import ${module.text} in ${name}`)
      }
      if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) {
        const candidate = node.text.replace(/^\.\//, '').replace(/^\/?app-assets\//, '')
        if (candidate.endsWith('.js') && known.has(candidate)) dependencies.add(candidate)
      }
      ts.forEachChild(node, inspect)
    }
    inspect(parseJavaScript(source, name))
    for (const dependency of dependencies) await visit(dependency)
  }
  for (const root of roots) await visit(root)
  if (![profile.vue, profile.i18n, profile.misc].every((name) => reachable.has(name))) {
    throw new Error('Expected vendors are not reachable from the active entry')
  }
  const vendors = {
    [profile.i18n]: await buildVendor("export {createI18n as c, useI18n as u} from 'vue-i18n'", profile,
      requireFrontend.resolve('vue-i18n/dist/vue-i18n.runtime.mjs')),
    'vendor-dompurify-secure.js': await buildVendor("export {default} from 'dompurify'", profile,
      join(repository, 'frontend/node_modules/dompurify/dist/purify.es.mjs')),
  }
  await mkdir(destination, { recursive: true })
  if ((await readdir(output)).some((name) => name !== 'app-assets')) throw new Error('Output directory must be empty')
  if ((await readdir(destination)).length) throw new Error('Workbench release directory already contains files')
  const manifest = { release, versions, baseline_index_sha256: sha256(index), files: {} }
  for (const name of names) {
    if (name.endsWith('.js') && !reachable.has(name)) continue
    const before = await readFile(join(assets, name))
    let after = before
    if (name === profile.i18n) after = Buffer.from(vendors[name])
    else if (name.endsWith('.js')) {
      let source = before.toString('utf8')
      if (name === profile.misc) source = replacePurify(source, profile.purifyExport)
      after = Buffer.from(rewriteAssetPaths(source, prefix))
    }
    const target = join(destination, name)
    await mkdir(dirname(target), { recursive: true })
    await writeFile(target, after)
    manifest.files[name] = { before: sha256(before), after: sha256(after) }
  }
  await writeFile(join(destination, 'vendor-dompurify-secure.js'), vendors['vendor-dompurify-secure.js'])
  const newIndex = index.replaceAll('/app-assets/', prefix)
  await writeFile(join(output, 'index.html'), newIndex)
  try { await copyFile(join(baseline, 'logo.svg'), join(output, 'logo.svg')) } catch (error) {
    if (error.code !== 'ENOENT') throw error
  }
  manifest.index_sha256 = sha256(newIndex)
  manifest.dompurify_sha256 = sha256(vendors['vendor-dompurify-secure.js'])
  await writeFile(join(output, 'workbench-manifest.json'), JSON.stringify(manifest, null, 2) + '\n')
  return manifest
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const [baseline, output, release] = process.argv.slice(2)
  if (!baseline || !output || !release || process.argv.length !== 5) {
    throw new Error('Usage: node build-workbench-security.mjs BASELINE OUTPUT RELEASE')
  }
  const manifest = await buildWorkbench({ baseline, output, release })
  console.log(JSON.stringify({ release: manifest.release, versions: manifest.versions, files: Object.keys(manifest.files).length }))
}
