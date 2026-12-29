<script setup lang="ts">
import { computed, defineComponent, h, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { createXReport, xPeriod } from '@/utils/xConversions'
import '@/styles/xConversions.css'

const { locale } = useI18n()
const english = computed(() => locale.value === 'en-US')
const XReport = createXReport(defineComponent, h, adminAPI.getDashboardOverview)
const revision = ref(1)
const period = ref(xPeriod(7))
const draft = ref({ ...period.value })
const ranges = [1, -1, 7, 30]
const valid = computed(() => {
  const { from, to } = draft.value
  return from && to && from <= to && to <= xPeriod(1).to && Date.parse(to) - Date.parse(from) < 93 * 86400000
})

function apply(days?: number) {
  if (days) draft.value = xPeriod(days)
  if (!valid.value) return
  period.value = { ...draft.value }
  revision.value++
}
</script>

<template>
  <div class="space-y-4 min-w-0">
    <h1 class="text-2xl font-semibold">{{ english ? 'Channel traffic' : locale === 'zh-TW' ? '管道流量統計' : '渠道流量统计' }}</h1>
    <form class="flex flex-wrap items-center gap-2 text-sm" @submit.prevent="apply()">
      <button v-for="(days, i) in ranges" :key="days" type="button" class="rounded-md border px-3 py-2" @click="apply(days)">
        {{ (english ? ['Today', 'Yesterday', '7 days', '30 days'] : ['今天', '昨天', '近 7 天', '近 30 天'])[i] }}
      </button>
      <input v-model="draft.from" type="date" class="rounded-md border bg-background p-2" :aria-label="english ? 'From' : '开始日期'" :max="draft.to" />
      <input v-model="draft.to" type="date" class="rounded-md border bg-background p-2" :aria-label="english ? 'To' : '结束日期'" :min="draft.from" :max="xPeriod(1).to" />
      <button type="submit" class="rounded-md bg-foreground px-4 py-2 text-background disabled:opacity-50" :disabled="!valid">{{ english ? 'Refresh' : '刷新' }}</button>
      <span v-if="!valid" role="alert">{{ english ? 'Select up to 93 days' : '请选择不超过 93 天的有效日期' }}</span>
    </form>
    <XReport :from-day="period.from" :to-day="period.to" :revision="revision" :locale="locale" />
  </div>
</template>
