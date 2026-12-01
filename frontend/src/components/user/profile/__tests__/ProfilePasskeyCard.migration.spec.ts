import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ProfilePasskeyCard from '../ProfilePasskeyCard.vue'

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  migrateTotp: vi.fn(),
  register: vi.fn(),
  registerForMigration: vi.fn(),
  stepUp: vi.fn(),
  getStatus: vi.fn(),
  logout: vi.fn(),
  replace: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn()
}))

vi.mock('@/api', () => ({
  passkeyAPI: {
    isSupported: () => true,
    list: mocks.list,
    migrateTotp: mocks.migrateTotp,
    register: mocks.register,
    registerForMigration: mocks.registerForMigration,
    stepUp: mocks.stepUp
  },
  totpAPI: { getStatus: mocks.getStatus }
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ logout: mocks.logout }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ replace: mocks.replace }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const credential = { id: 1, name: 'My key', created_at: '2026-12-01T00:00:00Z', backup: false }

async function mountCard() {
  const wrapper = mount(ProfilePasskeyCard, {
    props: { enabled: true, retireTotp: true },
    global: { stubs: { Icon: true } }
  })
  await flushPromises()
  return wrapper
}

describe('Profile passkey migration', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    mocks.list.mockResolvedValue([])
    mocks.getStatus.mockResolvedValue({ enabled: true, migration_required: true })
  })

  it('lets an enrolled account create its first replacement passkey with an app code', async () => {
    const wrapper = await mountCard()
    expect(wrapper.find('#passkey-migrate-code').exists()).toBe(false)

    await wrapper.get('button.btn-primary').trigger('click')
    expect(wrapper.find('#passkey-add-password').exists()).toBe(false)
    await wrapper.get('#passkey-name').setValue('New key')
    await wrapper.get('#passkey-add-code').setValue('012345')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(mocks.registerForMigration).toHaveBeenCalledWith('New key', '012345')
    expect(mocks.register).not.toHaveBeenCalled()
    expect(mocks.logout).not.toHaveBeenCalled()
  })

  it('clears the old session after successful migration and requests a fresh sign-in', async () => {
    mocks.list.mockResolvedValue([credential])
    const wrapper = await mountCard()
    const input = wrapper.get('#passkey-migrate-code')
    await input.setValue('123456')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(mocks.migrateTotp).toHaveBeenCalledWith('123456')
    expect(mocks.logout).toHaveBeenCalledTimes(1)
    expect(mocks.replace).toHaveBeenCalledWith('/login')
  })

  it('keeps the last credential after migration and verifies an existing passkey before adding a backup', async () => {
    mocks.getStatus.mockResolvedValue({ enabled: false, migration_required: false, passkey_required: true })
    mocks.list.mockResolvedValue([credential])
    const wrapper = await mountCard()

    expect(wrapper.get('button.text-red-600').attributes('disabled')).toBeDefined()
    expect(wrapper.find('#passkey-migrate-code').exists()).toBe(false)
    await wrapper.get('button.btn-primary').trigger('click')
    expect(wrapper.find('#passkey-add-password').exists()).toBe(false)
    await wrapper.get('#passkey-name').setValue('Backup key')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(mocks.stepUp).toHaveBeenCalledTimes(1)
    expect(mocks.register).toHaveBeenCalledWith('Backup key', '')
    expect(mocks.stepUp.mock.invocationCallOrder[0]).toBeLessThan(mocks.register.mock.invocationCallOrder[0])
  })
})
