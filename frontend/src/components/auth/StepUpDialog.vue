<template>
  <div v-if="controller.visible.value" class="fixed inset-0 z-[60] overflow-y-auto">
    <div class="flex min-h-full items-center justify-center p-4">
      <div class="fixed inset-0 bg-black/50 transition-opacity" @click="handleCancel"></div>

      <div class="relative w-full max-w-md transform rounded-xl bg-white p-6 shadow-xl transition-all dark:bg-dark-800">
        <div class="mb-6 text-center">
          <div class="mx-auto flex h-12 w-12 items-center justify-center rounded-full bg-primary-100 dark:bg-primary-900/30">
            <svg class="h-6 w-6 text-primary-600 dark:text-primary-400" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5">
              <path stroke-linecap="round" stroke-linejoin="round" d="M16.5 10.5V6.75a4.5 4.5 0 10-9 0v3.75m-.75 11.25h10.5a2.25 2.25 0 002.25-2.25v-6.75a2.25 2.25 0 00-2.25-2.25H6.75a2.25 2.25 0 00-2.25 2.25v6.75a2.25 2.25 0 002.25 2.25z" />
            </svg>
          </div>
          <h3 class="mt-4 text-xl font-semibold text-gray-900 dark:text-white">
            {{ t('stepUp.title') }}
          </h3>
          <p class="mt-2 text-sm text-gray-500 dark:text-gray-400">
            {{ t(passkeyRequired ? 'stepUp.passkeyHint' : 'stepUp.hint') }}
          </p>
        </div>

        <form v-if="!passkeyRequired" class="mb-4 space-y-3" @submit.prevent="verify(false)">
          <label class="block">
            <span class="input-label">{{ t('profile.currentPassword') }}</span>
            <input
              ref="passwordInput"
              v-model="password"
              type="password"
              autocomplete="current-password"
              class="input"
              :disabled="verifying"
            />
          </label>
          <button type="submit" class="btn btn-primary w-full" :disabled="verifying || !password">
            {{ t(verifying ? 'common.verifying' : 'stepUp.verifyWithPassword') }}
          </button>
        </form>

        <button
          v-if="passkeyAvailable"
          type="button"
          class="btn mb-4 w-full"
          :class="passkeyRequired ? 'btn-primary' : 'btn-secondary'"
          :disabled="verifying"
          @click="verify(true)"
        >
          {{ t(verifying ? 'common.verifying' : 'stepUp.verifyWithPasskey') }}
        </button>
        <p v-else-if="passkeyRequired" class="mb-4 text-center text-sm text-gray-500 dark:text-gray-400">
          {{ t('stepUp.passkeyUnsupported') }}
        </p>

        <button
          type="button"
          class="btn btn-secondary w-full"
          :disabled="verifying"
          @click="handleCancel"
        >
          {{ t('common.cancel') }}
        </button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore } from '@/stores'
import { passkeyAPI, verifyStepUpPassword } from '@/api'
import { stepUpFailureKey, type StepUpController } from '@/composables/useStepUp'

const props = defineProps<{ controller: StepUpController }>()
const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const passkeyRequired = computed(() => authStore.user?.passkey_required === true)
const passkeyAvailable = computed(() =>
  (passkeyRequired.value || appStore.cachedPublicSettings?.passkey_enabled === true) &&
  passkeyAPI.isSupported()
)

const verifying = ref(false)
const password = ref('')
const passwordInput = ref<HTMLInputElement | null>(null)

watch(() => props.controller.visible.value, (open) => {
  password.value = ''
  if (open) void nextTick(() => passwordInput.value?.focus())
})

async function verify(usePasskey: boolean) {
  if (verifying.value || (usePasskey ? !passkeyAvailable.value : passkeyRequired.value || !password.value)) return
  verifying.value = true
  try {
    const result = usePasskey ? await passkeyAPI.stepUp() : await verifyStepUpPassword(password.value)
    if (!result.verified) {
      appStore.showError(t('stepUp.verifyFailed'))
      return
    }
    props.controller.onVerified()
  } catch (error) {
    if (error instanceof DOMException && error.name === 'NotAllowedError') return
    const key = stepUpFailureKey(error)
    const message = (error as { message?: string } | undefined)?.message
    appStore.showError(key ? t(key) : message || t('stepUp.verifyFailed'))
  } finally {
    verifying.value = false
    password.value = ''
    if (props.controller.visible.value) void nextTick(() => passwordInput.value?.focus())
  }
}

function handleCancel() {
  if (!verifying.value) props.controller.onCancel()
}
</script>
