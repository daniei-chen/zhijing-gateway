import { flushPromises, mount } from '@vue/test-utils'
import { ref } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import StepUpDialog from '../StepUpDialog.vue'

const { account, settings, verifyPasskey, verifyPassword, showError } = vi.hoisted(() => ({
  account: { passkey_required: false },
  settings: { passkey_enabled: true },
  verifyPasskey: vi.fn(),
  verifyPassword: vi.fn(),
  showError: vi.fn()
}))

vi.mock('@/api', () => ({
  passkeyAPI: { isSupported: () => true, stepUp: verifyPasskey },
  verifyStepUpPassword: verifyPassword
}))
vi.mock('@/stores', () => ({
  useAppStore: () => ({ cachedPublicSettings: settings, showError }),
  useAuthStore: () => ({ user: account })
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

function renderDialog() {
  const controller = { visible: ref(true), onVerified: vi.fn(), onCancel: vi.fn() }
  return { controller, wrapper: mount(StepUpDialog, { props: { controller } }) }
}

describe('StepUpDialog', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    account.passkey_required = false
    settings.passkey_enabled = true
  })

  it('verifies the current password and clears it after submission', async () => {
    verifyPassword.mockResolvedValue({ verified: true })
    const { controller, wrapper } = renderDialog()
    const input = wrapper.get('input[autocomplete="current-password"]')
    await input.setValue(' current password ')
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(verifyPassword).toHaveBeenCalledWith(' current password ')
    expect(controller.onVerified).toHaveBeenCalledOnce()
    expect((input.element as HTMLInputElement).value).toBe('')
    expect(verifyPasskey).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('offers passkey verification for a passkey-only account', async () => {
    account.passkey_required = true
    verifyPasskey.mockResolvedValue({ verified: true })
    const { controller, wrapper } = renderDialog()
    expect(wrapper.find('input').exists()).toBe(false)
    await wrapper.get('button.btn-primary').trigger('click')
    await flushPromises()

    expect(verifyPasskey).toHaveBeenCalledOnce()
    expect(verifyPassword).not.toHaveBeenCalled()
    expect(controller.onVerified).toHaveBeenCalledOnce()
    wrapper.unmount()
  })
})
