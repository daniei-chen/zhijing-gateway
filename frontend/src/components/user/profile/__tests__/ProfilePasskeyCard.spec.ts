import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ProfilePasskeyCard from '../ProfilePasskeyCard.vue'

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  register: vi.fn(),
  stepUp: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn()
}))

vi.mock('@/api', () => ({
  passkeyAPI: {
    isSupported: () => true,
    list: mocks.list,
    register: mocks.register,
    stepUp: mocks.stepUp
  },
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const credential = { id: 1, name: 'My key', created_at: '2026-12-01T00:00:00Z', backup: false }

async function mountCard() {
  const wrapper = mount(ProfilePasskeyCard, {
    props: { enabled: true, passkeyRequired: true },
    global: { stubs: { Icon: true } }
  })
  await flushPromises()
  return wrapper
}

describe('Profile passkey management', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    mocks.list.mockResolvedValue([])
  })

  it('keeps the last credential and verifies an existing passkey before adding a backup', async () => {
    mocks.list.mockResolvedValue([credential])
    const wrapper = await mountCard()

    expect(wrapper.get('button.text-red-600').attributes('disabled')).toBeDefined()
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
