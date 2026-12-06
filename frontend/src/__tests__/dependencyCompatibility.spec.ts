// @vitest-environment node
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'

const require = createRequire(import.meta.url)
const ExcelJS = require('exceljs') as typeof import('exceljs')
const excelRequire = createRequire(require.resolve('exceljs'))
const archiverRequire = createRequire(excelRequire.resolve('archiver'))
const archiverUtils = archiverRequire('archiver-utils')
const eslintRequire = createRequire(require.resolve('eslint'))
const fileEntryCacheRequire = createRequire(eslintRequire.resolve('file-entry-cache'))
const flatCache = fileEntryCacheRequire('flat-cache')

describe('security dependency compatibility', () => {
  let fixtureDirectory: string

  beforeAll(() => {
    fixtureDirectory = mkdtempSync(join(tmpdir(), 'zhijing-dependency-{fixtures}-'))
  })

  afterAll(() => {
    expect(dirname(fixtureDirectory)).toBe(resolve(tmpdir()))
    rmSync(fixtureDirectory, { recursive: true, force: true })
  })

  it('round trips ExcelJS workbooks with the installed archive dependencies', async () => {
    const workbook = new ExcelJS.Workbook()
    const sheet = workbook.addWorksheet('Usage')
    sheet.addRow(['API Key', 'Requests', 'Cost'])
    sheet.addRow(['住宅代理用量', 7, 0.125])

    const buffer = await workbook.xlsx.writeBuffer()
    const restored = new ExcelJS.Workbook()
    await restored.xlsx.load(buffer)

    const restoredSheet = restored.getWorksheet('Usage')!
    expect(restoredSheet.getCell('A2').value).toBe('住宅代理用量')
    expect(restoredSheet.getCell('B2').value).toBe(7)
    expect(restoredSheet.getCell('C2').value).toBe(0.125)
  })

  it('keeps absolute archive exclusions effective when cwd contains braces', () => {
    const archiveDirectory = join(fixtureDirectory, 'archive')
    mkdirSync(join(archiveDirectory, 'private'), { recursive: true })
    writeFileSync(join(archiveDirectory, 'public.txt'), 'public')
    writeFileSync(join(archiveDirectory, 'private', 'secret.txt'), 'private')

    const files = archiverUtils.file.expand({
      cwd: archiveDirectory,
      nodir: true,
      ignore: join(archiveDirectory, 'private', '**').replace(/\\/g, '/'),
    }, '**/*.txt')

    expect(files).toEqual(['public.txt'])
  })

  it('persists and removes the literal lint cache path with glob disabled', () => {
    const cacheFilename = 'lint[cache].json'
    const neighboringFile = join(fixtureDirectory, 'lintc.json')
    writeFileSync(neighboringFile, 'preserve')
    const cache = flatCache.create(cacheFilename, fixtureDirectory)
    cache.setKey('source.vue', { linted: true })
    cache.save()

    const loaded = flatCache.create(cacheFilename, fixtureDirectory)
    expect(loaded.getKey('source.vue')).toEqual({ linted: true })
    expect(loaded.removeCacheFile()).toBe(true)
    expect(existsSync(join(fixtureDirectory, cacheFilename))).toBe(false)
    expect(existsSync(neighboringFile)).toBe(true)
  })
})
