import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import TotpStepUpDialog from '../TotpStepUpDialog.vue'
import { useStepUp } from '@/composables/useStepUp'

const { settings, verifyPasskey, verifyTotp, showError } = vi.hoisted(() => ({
  settings: { totp_retirement_enabled: true },
  verifyPasskey: vi.fn(),
  verifyTotp: vi.fn(),
  showError: vi.fn()
}))

vi.mock('@/api', () => ({
  passkeyAPI: { isSupported: () => true, stepUp: verifyPasskey },
  totpAPI: { stepUp: verifyTotp }
}))
vi.mock('@/stores', () => ({
  useAppStore: () => ({ cachedPublicSettings: settings, showError })
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)

describe('sensitive operation verification', () => {
  beforeEach(() => {
    settings.totp_retirement_enabled = true
    verifyPasskey.mockReset().mockResolvedValue({ verified: true, expires_in: 900 })
    verifyTotp.mockReset().mockResolvedValue({ verified: true, expires_in: 900 })
    showError.mockReset()
  })

  it('waits for a passkey assertion without exposing a TOTP input after retirement', async () => {
    const controller = useStepUp()
    const verification = controller.prompt()
    const wrapper = mount(TotpStepUpDialog, { props: { controller } })

    expect(wrapper.find('input[autocomplete="one-time-code"]').exists()).toBe(false)
    expect(verifyPasskey).not.toHaveBeenCalled()
    await wrapper.get('button.btn-primary').trigger('click')

    await expect(verification).resolves.toBe(true)
    expect(verifyPasskey).toHaveBeenCalledTimes(1)
    expect(verifyTotp).not.toHaveBeenCalled()
  })

  it('keeps the operation pending when the browser declines the passkey assertion', async () => {
    verifyPasskey.mockRejectedValue(new DOMException('cancelled', 'NotAllowedError'))
    const controller = useStepUp()
    const verification = controller.prompt()
    const wrapper = mount(TotpStepUpDialog, { props: { controller } })

    await wrapper.get('button.btn-primary').trigger('click')
    await flushPromises()

    expect(controller.visible.value).toBe(true)
    expect(showError).not.toHaveBeenCalled()
    expect(verifyTotp).not.toHaveBeenCalled()
    await wrapper.get('button.btn-secondary').trigger('click')
    await expect(verification).resolves.toBe(false)
  })

  it('preserves TOTP verification before the retirement setting takes effect', async () => {
    settings.totp_retirement_enabled = false
    const controller = useStepUp()
    const verification = controller.prompt()
    const wrapper = mount(TotpStepUpDialog, { props: { controller } })

    expect(wrapper.find('button.btn-primary').exists()).toBe(false)
    await wrapper.get('input[autocomplete="one-time-code"]').setValue('123456')

    await expect(verification).resolves.toBe(true)
    expect(verifyTotp).toHaveBeenCalledWith('123456')
    expect(verifyPasskey).not.toHaveBeenCalled()
  })
})
