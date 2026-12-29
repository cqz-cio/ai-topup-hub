<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useAppStore } from '../../stores/app'
import { useAnnouncement, type HomeAnnouncement } from '../../composables/useAnnouncement'
import { useLocalized } from '../../composables/useProduct'
import AnnouncementModal from '../AnnouncementModal.vue'
import WechatPaymentNotice from './WechatPaymentNotice.vue'
import { entryNoticeSession, selectEntryPanel, wechatPaymentNotice } from './entryNotice'

const route = useRoute()
const app = useAppStore()
const { shouldShow } = useAnnouncement()
const { getLocalizedText } = useLocalized()
const guide = computed<HomeAnnouncement | null>(() => app.config?.announcement?.version ? app.config.announcement : null)
const paymentVersion = computed(() => wechatPaymentNotice.enabled && !app.isResellerTenant ? wechatPaymentNotice.version : '')
const panel = ref<ReturnType<typeof selectEntryPanel>>(null)

watch([() => route.path, () => app.config?.template_mode, paymentVersion, () => guide.value?.version], () => {
  panel.value = selectEntryPanel({
    route: route.name, listMode: app.config?.template_mode === 'list', paymentVersion: paymentVersion.value,
    receipt: entryNoticeSession.read(), guideVersion: guide.value?.version || '', autoShowGuide: shouldShow(guide.value),
  })
}, { immediate: true })

function leavePayment(openGuide: boolean) {
  if (panel.value !== 'payment') return
  entryNoticeSession.dismiss(paymentVersion.value, guide.value?.version || '')
  panel.value = openGuide && guide.value ? 'guide' : null
}
</script>

<template>
  <WechatPaymentNotice v-if="panel === 'payment'" :guide-title="guide ? getLocalizedText(guide.title) : null" @dismiss="leavePayment(false)" @guide="leavePayment(true)" />
  <AnnouncementModal v-else-if="guide" :announcement="guide" :visible="panel === 'guide'" @update:visible="panel = $event ? 'guide' : null" />
</template>
