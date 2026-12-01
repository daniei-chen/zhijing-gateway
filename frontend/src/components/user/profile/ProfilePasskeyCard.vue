<template>
  <div class="card">
    <div class="flex items-start justify-between border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <div>
        <h2 class="text-lg font-medium text-gray-900 dark:text-white">
          {{ t('profile.passkey.title') }}
        </h2>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
          {{ t('profile.passkey.description') }}
        </p>
      </div>
      <button
        v-if="enabled && supported && !showAddForm && (!retireTotp || migrationStatus)"
        type="button"
        class="btn btn-primary"
        :disabled="busy"
        @click="showAddForm = true"
      >
        {{ t('profile.passkey.add') }}
      </button>
    </div>

    <div class="px-6 py-6">
      <div v-if="!enabled" class="mb-5 text-sm text-gray-500 dark:text-gray-400">
        {{ t('profile.passkey.featureDisabled') }}
      </div>
      <div v-if="enabled && !supported" class="mb-5 text-sm text-amber-600 dark:text-amber-400">
        {{ t('profile.passkey.unsupported') }}
      </div>
      <div
        v-if="retireTotp && migrationStatusFailed"
        class="mb-5 flex flex-wrap items-center justify-between gap-3 text-sm text-amber-700 dark:text-amber-400"
      >
        <p>{{ t('profile.passkey.migrationLoadFailed') }}</p>
        <button type="button" class="btn btn-secondary btn-sm" @click="loadMigrationStatus">
          {{ t('profile.passkey.retryStatus') }}
        </button>
      </div>
      <div
        v-if="migrationRequired"
        class="mb-5 space-y-3 rounded-lg border border-amber-200 bg-amber-50 p-4 text-sm text-amber-900 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-300"
      >
        <h3 class="font-semibold">{{ t('profile.passkey.migrationTitle') }}</h3>
        <p>{{ t('profile.passkey.migrationHint') }}</p>
        <p v-if="!loading && credentials.length === 0">{{ t('profile.passkey.migrationAddFirst') }}</p>
        <form
          v-if="supported && enabled && credentials.length > 0"
          class="flex flex-wrap items-end gap-3"
          @submit.prevent="migrateTotp"
        >
          <div>
            <label for="passkey-migrate-code" class="input-label">
              {{ t('profile.passkey.migrationCode') }}
            </label>
            <input
              id="passkey-migrate-code"
              v-model.trim="migrationCode"
              type="text"
              inputmode="numeric"
              autocomplete="one-time-code"
              maxlength="6"
              class="input"
              :disabled="busy"
            />
          </div>
          <button
            type="submit"
            class="btn btn-primary"
            :disabled="busy || !isTotpCode(migrationCode)"
          >
            {{ t('profile.passkey.migrate') }}
          </button>
        </form>
      </div>
      <p v-else-if="passkeyRequired" class="mb-5 text-sm text-gray-500 dark:text-gray-400">
        {{ t('profile.passkey.migrationCompleteHint') }}
      </p>
      <div>
        <form
          v-if="enabled && supported && showAddForm"
          class="mb-5 flex flex-col gap-3 rounded-lg border border-gray-200 p-4 dark:border-dark-700"
          @submit.prevent="addPasskey"
        >
          <div class="grid gap-3 sm:grid-cols-2">
            <div>
              <label for="passkey-name" class="input-label">{{ t('profile.passkey.name') }}</label>
              <input
                id="passkey-name"
                v-model="newName"
                class="input"
                maxlength="100"
                :placeholder="t('profile.passkey.namePlaceholder')"
                autofocus
              />
            </div>
            <div v-if="migrationRequired">
              <label for="passkey-add-code" class="input-label">{{
                t('profile.passkey.migrationCode')
              }}</label>
              <input
                id="passkey-add-code"
                v-model.trim="newTotpCode"
                type="text"
                inputmode="numeric"
                autocomplete="one-time-code"
                maxlength="6"
                class="input"
                :disabled="busy"
              />
            </div>
            <div v-else-if="!passkeyRequired">
              <label for="passkey-add-password" class="input-label">{{
                t('profile.currentPassword')
              }}</label>
              <input
                id="passkey-add-password"
                v-model="newPassword"
                type="password"
                autocomplete="current-password"
                class="input"
                :placeholder="t('profile.passkey.passwordPlaceholder')"
              />
            </div>
            <p v-else class="self-end text-sm text-gray-500 dark:text-gray-400">
              {{ t('profile.passkey.existingPasskeyRequired') }}
            </p>
          </div>
          <div class="flex justify-end gap-2">
            <button type="button" class="btn btn-secondary" :disabled="busy" @click="cancelAdd">
              {{ t('common.cancel') }}
            </button>
            <button type="submit" class="btn btn-primary" :disabled="busy || !canAddPasskey">
              {{ busy ? t('common.processing') : t('profile.passkey.continue') }}
            </button>
          </div>
        </form>

        <div v-if="loading" class="flex justify-center py-6">
          <div class="h-8 w-8 animate-spin rounded-full border-b-2 border-primary-500"></div>
        </div>

        <div
          v-else-if="credentials.length === 0"
          class="rounded-lg border border-dashed border-gray-200 px-4 py-8 text-center text-sm text-gray-500 dark:border-dark-700 dark:text-gray-400"
        >
          {{ t('profile.passkey.empty') }}
        </div>

        <div v-else class="divide-y divide-gray-100 dark:divide-dark-700">
          <div
            v-for="credential in credentials"
            :key="credential.id"
            class="flex items-center justify-between gap-4 py-4 first:pt-0 last:pb-0"
          >
            <div class="min-w-0">
              <div class="flex items-center gap-2">
                <Icon name="key" size="md" class="shrink-0 text-primary-500" />
                <p class="truncate font-medium text-gray-900 dark:text-white">
                  {{ credential.name }}
                </p>
                <span
                  v-if="credential.backup"
                  class="rounded-full bg-green-50 px-2 py-0.5 text-xs text-green-700 dark:bg-green-900/30 dark:text-green-300"
                >
                  {{ t('profile.passkey.synced') }}
                </span>
              </div>
              <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ t('profile.passkey.createdAt', { date: formatDate(credential.created_at) }) }}
                <template v-if="credential.last_used_at">
                  · {{ t('profile.passkey.lastUsed', { date: formatDate(credential.last_used_at) }) }}
                </template>
              </p>
            </div>
            <div class="flex shrink-0 gap-2">
              <button
                type="button"
                class="btn btn-secondary btn-sm"
                :disabled="busy"
                @click="renamePasskey(credential)"
              >
                {{ t('common.edit') }}
              </button>
              <button
                type="button"
                class="btn btn-ghost btn-sm text-red-600 hover:bg-red-50 dark:text-red-300 dark:hover:bg-red-950/30"
                :disabled="busy || (passkeyRequired && credentials.length === 1)"
                @click="deletePasskey(credential)"
              >
                {{ t('common.delete') }}
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>

    <div v-if="deleteTarget" class="fixed inset-0 z-50 overflow-y-auto">
      <div class="flex min-h-full items-center justify-center p-4">
        <div class="fixed inset-0 bg-black/50 transition-opacity" @click="closeDeleteDialog"></div>
        <div
          class="relative w-full max-w-md transform rounded-xl bg-white p-6 shadow-xl transition-all dark:bg-dark-800"
        >
          <h3 class="text-lg font-semibold text-gray-900 dark:text-white">
            {{ t('profile.passkey.deleteTitle') }}
          </h3>
          <p class="mt-2 text-sm text-gray-500 dark:text-gray-400">
            {{ t('profile.passkey.deleteConfirm', { name: deleteTarget.name }) }}
          </p>
          <form class="mt-4 space-y-4" @submit.prevent="confirmDelete">
            <p v-if="passkeyRequired" class="text-sm text-gray-500 dark:text-gray-400">
              {{ t('profile.passkey.existingPasskeyRequired') }}
            </p>
            <div v-else>
              <label for="passkey-delete-password" class="input-label">{{
                t('profile.currentPassword')
              }}</label>
              <input
                id="passkey-delete-password"
                v-model="deletePassword"
                type="password"
                autocomplete="current-password"
                class="input"
                :placeholder="t('profile.passkey.passwordPlaceholder')"
                autofocus
              />
            </div>
            <div class="flex justify-end gap-3">
              <button type="button" class="btn btn-secondary" :disabled="busy" @click="closeDeleteDialog">
                {{ t('common.cancel') }}
              </button>
              <button
                type="submit"
                class="btn btn-danger"
                :disabled="busy || (!passkeyRequired && deletePassword.length === 0)"
              >
                {{ busy ? t('common.processing') : t('common.delete') }}
              </button>
            </div>
          </form>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { passkeyAPI, totpAPI, type PasskeyCredentialSummary } from '@/api'
import { Icon } from '@/components/icons'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import type { TotpStatus } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{ enabled: boolean; retireTotp?: boolean }>()

const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const router = useRouter()
const supported = passkeyAPI.isSupported()
const loading = ref(false)
const busy = ref(false)
const showAddForm = ref(false)
const newName = ref('')
const newPassword = ref('')
const newTotpCode = ref('')
const migrationCode = ref('')
const migrationStatus = ref<TotpStatus | null>(null)
const migrationStatusFailed = ref(false)
const deleteTarget = ref<PasskeyCredentialSummary | null>(null)
const deletePassword = ref('')
const credentials = ref<PasskeyCredentialSummary[]>([])

const migrationRequired = computed(() => props.retireTotp && migrationStatus.value?.migration_required === true)
const passkeyRequired = computed(() => migrationStatus.value?.passkey_required === true)
const canAddPasskey = computed(() => {
  if (migrationRequired.value) return isTotpCode(newTotpCode.value)
  return passkeyRequired.value || newPassword.value.length > 0
})

function isTotpCode(value: string): boolean {
  return /^\d{6}$/.test(value)
}

function extractErrorMessage(error: unknown, fallback: string): string {
  return extractApiErrorMessage(error, fallback, {
    PASSKEY_LAST_REQUIRED: t('profile.passkey.lastRequired'),
    PASSKEY_STEP_UP_REQUIRED: t('profile.passkey.existingPasskeyRequired'),
    TOTP_RETIREMENT_ACTIVE: t('profile.passkey.migrationTitle'),
    TOTP_INVALID_CODE: t('auth.invalidCode')
  })
}

async function loadMigrationStatus(): Promise<void> {
  migrationStatus.value = null
  migrationStatusFailed.value = false
  if (!props.retireTotp) return
  try {
    migrationStatus.value = await totpAPI.getStatus()
  } catch {
    migrationStatusFailed.value = true
  }
}

async function loadCredentials(): Promise<void> {
  if (!props.enabled) {
    credentials.value = []
    return
  }
  loading.value = true
  try {
    credentials.value = await passkeyAPI.list()
  } catch (error) {
    // 字符串错误码在 reason 字段（code 是数字状态码）；
    // 设置变更竞态下后端仍可能返回 PASSKEY_DISABLED，静默处理
    const reason = (error as { reason?: string }).reason
    if (reason !== 'PASSKEY_DISABLED') {
      appStore.showError(t('profile.passkey.loadFailed'))
    }
  } finally {
    loading.value = false
  }
}

async function addPasskey(): Promise<void> {
  if (busy.value || !canAddPasskey.value) return
  busy.value = true
  try {
    if (migrationRequired.value) {
      await passkeyAPI.registerForMigration(newName.value.trim(), newTotpCode.value)
    } else if (passkeyRequired.value) {
      await passkeyAPI.stepUp()
      await passkeyAPI.register(newName.value.trim(), '')
    } else {
      await passkeyAPI.register(newName.value.trim(), newPassword.value)
    }
    appStore.showSuccess(t('profile.passkey.added'))
    cancelAdd()
    await loadCredentials()
  } catch (error) {
    if (!(error instanceof DOMException && error.name === 'NotAllowedError')) {
      appStore.showError(extractErrorMessage(error, t('profile.passkey.addFailed')))
    }
  } finally {
    busy.value = false
  }
}

function cancelAdd(): void {
  showAddForm.value = false
  newName.value = ''
  newPassword.value = ''
  newTotpCode.value = ''
}

async function migrateTotp(): Promise<void> {
  if (busy.value || !migrationRequired.value || !isTotpCode(migrationCode.value)) return
  busy.value = true
  try {
    await passkeyAPI.migrateTotp(migrationCode.value)
    await authStore.logout()
    await router.replace('/login')
    appStore.showSuccess(t('profile.passkey.migrated'))
  } catch (error) {
    if (!(error instanceof DOMException && error.name === 'NotAllowedError')) {
      appStore.showError(extractErrorMessage(error, t('profile.passkey.migrationFailed')))
    }
  } finally {
    busy.value = false
    migrationCode.value = ''
  }

}

async function renamePasskey(credential: PasskeyCredentialSummary): Promise<void> {
  const name = window.prompt(t('profile.passkey.renamePrompt'), credential.name)?.trim()
  if (!name || name === credential.name) return
  busy.value = true
  try {
    await passkeyAPI.rename(credential.id, name)
    credential.name = name
    appStore.showSuccess(t('profile.passkey.renamed'))
  } catch {
    appStore.showError(t('profile.passkey.renameFailed'))
  } finally {
    busy.value = false
  }
}

function deletePasskey(credential: PasskeyCredentialSummary): void {
  deleteTarget.value = credential
  deletePassword.value = ''
}

function closeDeleteDialog(): void {
  if (busy.value) return
  resetDeleteDialog()
}

function resetDeleteDialog(): void {
  deleteTarget.value = null
  deletePassword.value = ''
}

async function confirmDelete(): Promise<void> {
  const credential = deleteTarget.value
  if (busy.value || !credential || (!passkeyRequired.value && deletePassword.value.length === 0)) return
  busy.value = true
  try {
    if (passkeyRequired.value) {
      await passkeyAPI.stepUp()
    }
    await passkeyAPI.remove(credential.id, passkeyRequired.value ? '' : deletePassword.value)
    credentials.value = credentials.value.filter((item) => item.id !== credential.id)
    appStore.showSuccess(t('profile.passkey.deleted'))
    resetDeleteDialog()
  } catch (error) {
    if (!(error instanceof DOMException && error.name === 'NotAllowedError')) {
      appStore.showError(extractErrorMessage(error, t('profile.passkey.deleteFailed')))
    }
  } finally {
    busy.value = false
  }
}

function formatDate(value: string): string {
  return new Intl.DateTimeFormat(undefined, {
    year: 'numeric',
    month: 'short',
    day: 'numeric'
  }).format(new Date(value))
}

watch(
  () => props.enabled,
  () => {
    void loadCredentials()
  },
  { immediate: true }
)

watch(() => props.retireTotp, () => { void loadMigrationStatus() }, { immediate: true })
</script>
