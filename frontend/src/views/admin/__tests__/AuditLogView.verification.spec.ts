import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AuditLogView from '../AuditLogView.vue'

const { settings, assertion, clear, getTotpStatus, list, showError } = vi.hoisted(() => ({
  settings: { totp_retirement_enabled: true },
  assertion: vi.fn(),
  clear: vi.fn(),
  getTotpStatus: vi.fn(),
  list: vi.fn(),
  showError: vi.fn()
}))

vi.mock('@/api', () => ({
  passkeyAPI: { isSupported: () => true, assertion },
  totpAPI: { getStatus: getTotpStatus }
}))
vi.mock('@/api/admin', () => ({ adminAPI: { audit: { clear, list } } }))
vi.mock('@/stores', () => ({
  useAppStore: () => ({ cachedPublicSettings: settings, showError, showSuccess: vi.fn() })
}))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key })
}))

enableAutoUnmount(afterEach)

function mountView() {
  return mount(AuditLogView, {
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: { template: '<div><slot name="filters" /></div>' },
        Select: true,
        BaseDialog: {
          props: ['show', 'title'],
          template: '<div v-if="show" class="verification"><slot /><slot name="footer" /></div>'
        },
        ConfirmDialog: {
          props: ['show'],
          emits: ['confirm'],
          template: '<button v-if="show" class="confirm-purge" @click="$emit(\'confirm\')" />'
        }
      }
    }
  })
}

describe('audit log purge verification', () => {
  beforeEach(() => {
    settings.totp_retirement_enabled = true
    assertion.mockReset()
    clear.mockReset().mockResolvedValue({ deleted: 7 })
    getTotpStatus.mockReset().mockResolvedValue({ enabled: true })
    list.mockReset().mockResolvedValue({ items: [], total: 0 })
    showError.mockReset()
  })

  it('sends only a fresh audit-clear assertion after both explicit actions', async () => {
    const proof = { session_token: 'fresh-challenge', credential: { type: 'public-key' } }
    assertion.mockResolvedValue(proof)
    const wrapper = mountView()

    await wrapper.get('button.btn-danger').trigger('click')
    await wrapper.get('button.confirm-purge').trigger('click')
    expect(wrapper.find('input[autocomplete="one-time-code"]').exists()).toBe(false)
    expect(assertion).not.toHaveBeenCalled()
    expect(clear).not.toHaveBeenCalled()

    await wrapper.get('.verification button.btn-danger').trigger('click')
    await flushPromises()

    expect(assertion).toHaveBeenCalledWith('audit-clear')
    expect(clear).toHaveBeenCalledWith(proof)
    expect(getTotpStatus).not.toHaveBeenCalled()
  })

  it('does not request deletion when passkey verification is cancelled', async () => {
    assertion.mockRejectedValue(new DOMException('cancelled', 'NotAllowedError'))
    const wrapper = mountView()

    await wrapper.get('button.btn-danger').trigger('click')
    await wrapper.get('button.confirm-purge').trigger('click')
    await wrapper.get('.verification button.btn-danger').trigger('click')
    await flushPromises()

    expect(clear).not.toHaveBeenCalled()
    expect(showError).not.toHaveBeenCalled()
    expect(wrapper.find('.verification').exists()).toBe(true)
  })
})
