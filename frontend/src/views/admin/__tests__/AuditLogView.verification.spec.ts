import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AuditLogView from '../AuditLogView.vue'

const { settings, account, assertion, clear, list, showError } = vi.hoisted(() => ({
  settings: { passkey_enabled: true },
  account: { passkey_required: true },
  assertion: vi.fn(),
  clear: vi.fn(),
  list: vi.fn(),
  showError: vi.fn()
}))

vi.mock('@/api', () => ({
  passkeyAPI: { isSupported: () => true, assertion }
}))
vi.mock('@/api/admin', () => ({ adminAPI: { audit: { clear, list } } }))
vi.mock('@/stores', () => ({
  useAppStore: () => ({ cachedPublicSettings: settings, showError, showSuccess: vi.fn() }),
  useAuthStore: () => ({ user: account })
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
    account.passkey_required = true
    assertion.mockReset()
    clear.mockReset().mockResolvedValue({ deleted: 7 })
    list.mockReset().mockResolvedValue({ items: [], total: 0 })
    showError.mockReset()
  })

  it('sends only a fresh audit-clear assertion after both explicit actions', async () => {
    const proof = { session_token: 'fresh-challenge', credential: { type: 'public-key' } }
    assertion.mockResolvedValue(proof)
    const wrapper = mountView()

    await wrapper.get('button.btn-danger').trigger('click')
    await wrapper.get('button.confirm-purge').trigger('click')
    expect(wrapper.find('input[autocomplete="current-password"]').exists()).toBe(false)
    expect(assertion).not.toHaveBeenCalled()
    expect(clear).not.toHaveBeenCalled()

    await wrapper.get('.verification button.btn-danger').trigger('click')
    await flushPromises()

    expect(assertion).toHaveBeenCalledWith('audit-clear')
    expect(clear).toHaveBeenCalledWith(proof)
  })

  it('asks for the current password before clearing logs for a password account', async () => {
    account.passkey_required = false
    const wrapper = mountView()
    await wrapper.get('button.btn-danger').trigger('click')
    await wrapper.get('button.confirm-purge').trigger('click')
    expect(clear).not.toHaveBeenCalled()

    await wrapper.get('input[autocomplete="current-password"]').setValue('account password')
    await wrapper.get('.verification button.btn-danger').trigger('click')
    await flushPromises()

    expect(clear).toHaveBeenCalledWith('account password')
    expect(assertion).not.toHaveBeenCalled()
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
