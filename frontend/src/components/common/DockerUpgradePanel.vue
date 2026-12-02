<template>
  <section class="space-y-2 rounded-lg border border-gray-200 p-3 text-xs dark:border-dark-700">
    <h3 class="font-semibold text-gray-900 dark:text-white">{{ t('version.dockerUpgrade.title') }}</h3>
    <div role="status" class="space-y-2 text-gray-600 dark:text-dark-300">
      <p v-if="!statusLoaded">{{ t('version.dockerUpgrade.check') }}</p>
      <p v-else-if="!available">{{ t('version.dockerUpgrade.unavailable') }}</p>
      <p v-if="job" :class="{ 'text-red-700 dark:text-red-400': job.state === 'rollback_failed' }">
        {{ t(`version.dockerUpgrade.${job.state}`, { version: job.version }) }}
      </p>
      <p v-if="manifestMissing">{{ t('version.dockerUpgrade.manifestMissing') }}</p>
      <p v-if="errorMessage" class="text-red-700 dark:text-red-400">{{ errorMessage }}</p>
    </div>

    <template v-if="canUpgrade">
      <template v-if="confirmedVersion === targetVersion">
        <p class="text-gray-600 dark:text-dark-300">{{ t('version.dockerUpgrade.confirm') }}</p>
        <div class="flex flex-wrap gap-2">
          <button type="button" class="btn btn-primary btn-sm" @click="submit">
            {{ t('common.confirm') }}
          </button>
          <button type="button" class="btn btn-secondary btn-sm" @click="confirmedVersion = ''">
            {{ t('common.cancel') }}
          </button>
        </div>
      </template>
      <button
        v-else
        type="button"
        class="btn btn-primary btn-sm w-full"
        @click="confirmedVersion = targetVersion"
      >
        {{ t('version.dockerUpgrade.start', { version: targetVersion }) }}
      </button>
    </template>
    <p v-if="submitting" role="status" class="text-gray-600 dark:text-dark-300">{{ t('version.updating') }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getDockerUpgradeStatus, startDockerUpgrade, type DockerUpgradeJob } from '@/api/admin/system'

const props = defineProps<{ currentVersion: string; targetVersion: string; manifestMissing: boolean }>()
const emit = defineEmits<{ settled: [] }>()
const { t } = useI18n()

const statusLoaded = ref(false)
const available = ref(false)
const job = ref<DockerUpgradeJob | null>(null)
const confirmedVersion = ref('')
const submitting = ref(false)
const errorMessage = ref('')
const canUpgrade = computed(() =>
  available.value && Boolean(props.targetVersion) && !submitting.value &&
  job.value?.state !== 'running' && job.value?.state !== 'rollback_failed'
)
let timer: ReturnType<typeof setInterval> | undefined
let polling = false
let requestEpoch = 0
let refreshedJob = ''

async function refreshStatus() {
  if (polling || submitting.value || document.visibilityState === 'hidden') return
  polling = true
  const epoch = requestEpoch
  try {
    const status = await getDockerUpgradeStatus()
    if (epoch !== requestEpoch) return
    const previous = job.value
    job.value = status.job
    available.value = true
    const next = status.job
    if (next && next.state !== 'running' && next.id !== refreshedJob &&
      ((previous?.id === next.id && previous.state === 'running') ||
        (next.state === 'succeeded' && props.currentVersion !== next.version))) {
      refreshedJob = next.id
      emit('settled')
    }
  } catch {
    if (epoch === requestEpoch) available.value = false
  } finally {
    if (epoch === requestEpoch) statusLoaded.value = true
    polling = false
  }
}

async function submit() {
  if (!canUpgrade.value || confirmedVersion.value !== props.targetVersion) return
  const version = confirmedVersion.value
  confirmedVersion.value = ''
  submitting.value = true
  errorMessage.value = ''
  ++requestEpoch
  try {
    job.value = await startDockerUpgrade(version)
  } catch (error) {
    const failure = error as { reason?: string; message?: string; step_up_handled?: string }
    if (failure.step_up_handled !== 'cancelled') {
      errorMessage.value = failure.reason === 'DOCKER_UPGRADE_BUSY'
        ? t('version.dockerUpgrade.busy')
        : failure.message || t('version.dockerUpgrade.requestFailed')
    }
  } finally {
    submitting.value = false
    if (timer !== undefined) void refreshStatus()
  }
}

onMounted(() => {
  void refreshStatus()
  timer = setInterval(refreshStatus, 4000)
})
onBeforeUnmount(() => {
  clearInterval(timer)
  timer = undefined
  ++requestEpoch
})
</script>
