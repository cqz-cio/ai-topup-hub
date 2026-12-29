<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useNow } from '@vueuse/core'
import { RouterLink } from 'vue-router'

const props = defineProps<{ count:number | null; oldestAt?:string | null; failed:boolean; dashboard?:boolean; selected?:boolean }>()
const { t } = useI18n()
const now = useNow({ interval: 30_000 })
const waitLabel = computed(() => {
  if (props.failed) return t('operatorActions.unavailable')
  if (props.count === null) return t('operatorActions.loading')
  if (!props.count) return t('operatorActions.noWait')
  const entered = Date.parse(props.oldestAt ?? '')
  if (!Number.isFinite(entered)) return t('operatorActions.ageUnknown')
  const mins = Math.max(0, Math.floor((now.value.getTime() - entered) / 60_000))
  const hours = Math.floor(mins / 60)
  const duration = mins < 1 ? t('operatorActions.justNow')
    : mins < 60 ? t('operatorActions.minute', { n:mins })
    : hours < 24 ? t('operatorActions.hourMinute', { h:hours, m:mins % 60 })
    : t('operatorActions.dayHour', { d:Math.floor(hours / 24), h:hours % 24 })
  return t('operatorActions.oldest', { duration })
})
</script>

<template>
  <component :is="dashboard ? RouterLink : 'button'"
    :to="dashboard ? {path:'/procurement-orders', query:{status:'manual_review'}} : undefined"
    :type="dashboard ? undefined : 'button'" :aria-pressed="dashboard ? undefined : !!selected"
    class="block min-w-0 rounded-xl border bg-card p-4 text-left text-foreground transition-shadow hover:shadow-sm focus-visible:ring-2 focus-visible:ring-ring"
    :class="selected ? 'border-primary ring-1 ring-primary' : 'border-border'">
    <span class="block text-xs font-medium">{{ t('operatorActions.review') }}</span>
    <strong class="mt-1 block text-2xl">{{ count ?? '—' }}</strong>
    <span class="block break-words text-xs text-muted-foreground">{{ waitLabel }}</span>
    <span v-if="dashboard" class="mt-1 block text-xs text-muted-foreground">{{ t('operatorActions.allDates') }}</span>
  </component>
</template>
