import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import VersionBadge from '../VersionBadge.vue'
import type { DockerUpgradeJob, UpstreamVersionInfo } from '@/api/admin/system'

const VERSION_REFRESH_INTERVAL_MS = 15 * 60 * 1000
const fetchVersion = vi.fn()
const app = reactive({
  versionLoading: false,
  versionLoaded: true,
  versionCheckFailed: false,
  dockerUpgradeManaged: false,
  dockerImageAvailable: false,
  currentVersion: '0.1.145',
  latestVersion: '0.1.145',
  hasUpdate: false,
  releaseInfo: null,
  upstreamVersion: null as UpstreamVersionInfo | null,
  buildType: 'release',
  fetchVersion,
  clearVersionCache: vi.fn()
})
const auth = reactive({ isAdmin: true, isAuthenticated: true })
const route = reactive({ path: '/admin/dashboard' })
const { performUpdate, getRollbackVersions, getDockerUpgradeStatus, startDockerUpgrade } = vi.hoisted(() => ({
  performUpdate: vi.fn(),
  getRollbackVersions: vi.fn(),
  getDockerUpgradeStatus: vi.fn(),
  startDockerUpgrade: vi.fn()
}))

vi.mock('@/stores/app', () => ({ VERSION_REFRESH_INTERVAL_MS: 900_000 }))
vi.mock('@/stores', () => ({ useAppStore: () => app, useAuthStore: () => auth }))
vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copied: false, copyToClipboard: vi.fn() })
}))
vi.mock('vue-router', () => ({ useRoute: () => route }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, values?: Record<string, string>) =>
      values ? `${key} ${Object.values(values).join(' ')}` : key
  })
}))
vi.mock('@/api/admin/system', () => ({
  performUpdate,
  getRollbackVersions,
  getDockerUpgradeStatus,
  startDockerUpgrade,
  restartService: vi.fn(),
  rollback: vi.fn()
}))

let unmountBadge: (() => void) | undefined

function mountBadge() {
  const wrapper = mount(VersionBadge, {
    props: { version: '0.1.145' },
    global: { stubs: { Icon: true } }
  })
  unmountBadge = () => wrapper.unmount()
  return wrapper
}

describe('VersionBadge', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    fetchVersion.mockReset().mockResolvedValue(null)
    performUpdate.mockReset().mockResolvedValue({ need_restart: false })
    getRollbackVersions.mockReset().mockResolvedValue({ versions: [{ version: '0.1.144' }] })
    getDockerUpgradeStatus.mockReset().mockResolvedValue({ job: null })
    startDockerUpgrade.mockReset()
    app.dockerUpgradeManaged = false
    app.dockerImageAvailable = false
    app.versionCheckFailed = false
    auth.isAdmin = true
    auth.isAuthenticated = true
    route.path = '/admin/dashboard'
    app.hasUpdate = false
    app.latestVersion = '0.1.145'
    app.upstreamVersion = {
      baseline_version: 'v0.2.21',
      latest_version: 'v0.2.26',
      status: 'behind',
      release_gap: 5,
      html_url: 'https://github.com/Wei-Shaw/sub2api/releases/tag/v0.2.26'
    }
  })

  afterEach(() => {
    unmountBadge?.()
    unmountBadge = undefined
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  it('shows both version lines and the tracked release count without offering a local update solely for upstream drift', async () => {
    const wrapper = mountBadge()
    const badge = wrapper.get('button[aria-expanded]')
    expect(badge.attributes('aria-expanded')).toBe('false')
    expect(badge.text()).toContain('Sub2API')
    expect(badge.text()).toContain('v0.2.26')
    expect(badge.text()).toContain('version.upstreamBadgeGap 5')
    await badge.trigger('click')
    expect(wrapper.text()).toContain('version.localLatest v0.1.145')
    const comparison = wrapper.get('section[aria-label="version.upstreamTitle"]')
    expect(comparison.text()).toContain('v0.2.21')
    expect(comparison.text()).toContain('v0.2.26')
    expect(comparison.text()).toContain('version.upstreamReleaseGap 5')
    expect(comparison.get('a').attributes('href')).toContain('/Wei-Shaw/sub2api/releases/')
    expect(wrapper.text()).not.toContain('version.updateNow')
    expect(performUpdate).not.toHaveBeenCalled()
  })

  it('uses a status message when upstream has no verified count and keeps update and rollback on Zhijing', async () => {
    app.upstreamVersion = { ...app.upstreamVersion!, release_gap: undefined, stale: true }
    const wrapper = mountBadge()
    const badge = wrapper.get('button[aria-expanded]')
    expect(badge.text()).toContain('version.upstreamBadgeUpdate')
    await badge.trigger('click')
    expect(wrapper.text()).toContain('version.upstreamBehind')
    expect(wrapper.text()).toContain('version.upstreamStale')
    expect(wrapper.text()).not.toContain('version.upstreamReleaseGap')

    await wrapper.findAll('button').find((button) => button.text() === 'version.rollback')!.trigger('click')
    await flushPromises()
    await wrapper.findAll('button').find((button) => button.text().includes('v0.1.144'))!.trigger('click')
    await wrapper.findAll('button').find((button) => button.text() === 'version.deployDocker')!.trigger('click')
    expect(wrapper.get('code').text()).toContain('ghcr.io/daniei-chen/zhijing-gateway:0.1.144')

    app.hasUpdate = true
    app.latestVersion = '0.1.146'
    await wrapper.vm.$nextTick()
    await wrapper.findAll('button').find((button) => button.text() === 'version.updateNow')!.trigger('click')
    expect(performUpdate).toHaveBeenCalledWith()
  })

  it('starts the confirmed official Docker update and refreshes after the host reports success', async () => {
    app.dockerUpgradeManaged = true
    app.dockerImageAvailable = true
    app.hasUpdate = true
    app.latestVersion = '0.2.27'
    const running: DockerUpgradeJob = { id: 'host-job', version: '0.2.27', state: 'running' }
    startDockerUpgrade.mockImplementation(async () => {
      getDockerUpgradeStatus.mockResolvedValue({ job: running })
      return running
    })

    const wrapper = mountBadge()
    await wrapper.get('button[aria-expanded]').trigger('click')
    await flushPromises()
    const upgradeButton = () =>
      wrapper.findAll('button').find((button) => button.text() === 'version.dockerUpgrade.start 0.2.27')
    expect(wrapper.text()).not.toContain('version.updateNow')
    expect(wrapper.text()).not.toContain('version.rollback')
    await upgradeButton()!.trigger('click')
    expect(startDockerUpgrade).not.toHaveBeenCalled()
    await wrapper.findAll('button').find((button) => button.text() === 'common.confirm')!.trigger('click')
    await flushPromises()
    expect(startDockerUpgrade).toHaveBeenCalledWith('0.2.27')
    expect(wrapper.text()).toContain('version.dockerUpgrade.running 0.2.27')
    expect(upgradeButton()).toBeUndefined()
    expect(performUpdate).not.toHaveBeenCalled()

    getDockerUpgradeStatus.mockResolvedValue({ job: { ...running, state: 'succeeded' } })
    await vi.advanceTimersByTimeAsync(4000)
    await flushPromises()
    expect(wrapper.text()).toContain('version.dockerUpgrade.succeeded 0.2.27')
    expect(fetchVersion).toHaveBeenCalledWith(true)
  })

  it('keeps the Docker action unavailable when the latest release lacks a manifest', async () => {
    app.dockerUpgradeManaged = true
    app.hasUpdate = true
    app.latestVersion = '0.2.27'
    const wrapper = mountBadge()
    await wrapper.get('button[aria-expanded]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('version.dockerUpgrade.manifestMissing')
    expect(wrapper.text()).not.toContain('version.dockerUpgrade.start')
    expect(wrapper.text()).not.toContain('version.updateNow')
  })

  it('polls only while the authenticated admin console is active and stops after unmount', async () => {
    const wrapper = mountBadge()
    const badge = wrapper.get('button[aria-expanded]')
    expect(fetchVersion.mock.calls).toEqual([[false]])
    fetchVersion.mockImplementationOnce(async () => {
      app.upstreamVersion = { ...app.upstreamVersion!, latest_version: 'v0.2.27', release_gap: 6 }
    })
    vi.advanceTimersByTime(VERSION_REFRESH_INTERVAL_MS)
    await wrapper.vm.$nextTick()
    expect(fetchVersion).toHaveBeenCalledTimes(2)
    expect(badge.attributes('aria-expanded')).toBe('false')
    expect(badge.text()).toContain('v0.2.27')
    expect(badge.text()).toContain('version.upstreamBadgeGap 6')

    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    vi.advanceTimersByTime(VERSION_REFRESH_INTERVAL_MS)
    expect(fetchVersion).toHaveBeenCalledTimes(2)
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange'))
    expect(fetchVersion).toHaveBeenCalledTimes(3)

    route.path = '/dashboard'
    await wrapper.vm.$nextTick()
    vi.advanceTimersByTime(VERSION_REFRESH_INTERVAL_MS)
    expect(fetchVersion).toHaveBeenCalledTimes(3)
    route.path = '/admin/dashboard'
    await wrapper.vm.$nextTick()
    expect(fetchVersion).toHaveBeenCalledTimes(4)

    wrapper.unmount()
    unmountBadge = undefined
    document.dispatchEvent(new Event('visibilitychange'))
    vi.advanceTimersByTime(VERSION_REFRESH_INTERVAL_MS)
    expect(fetchVersion.mock.calls).toEqual([[false], [false], [false], [false]])
  })

  it('shows the static installed version to non-admin users without starting checks', () => {
    auth.isAdmin = false
    const wrapper = mountBadge()
    expect(wrapper.text()).toBe('v0.1.145')
    expect(wrapper.find('button').exists()).toBe(false)
    vi.advanceTimersByTime(VERSION_REFRESH_INTERVAL_MS)
    expect(fetchVersion).not.toHaveBeenCalled()
  })
})
