<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { Clock3 } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { offerDeadline, timeLeft, type TimedOffer } from '../../utils/timedOffer'
import SaleTag from './SaleTag.vue'
import './timedOffer.css'

const props = defineProps<{ offer: TimedOffer; saving?: string; detail?: boolean }>()
const { t } = useI18n()
const now = ref(Date.now())
const timer = setInterval(() => { now.value = Date.now() }, 1000)
onUnmounted(() => clearInterval(timer))
const remaining = computed(() => timeLeft(offerDeadline(props.offer), now.value))
</script>
<template>
  <div class="sale-strip" :class="{ 'multi-day': remaining.days }" data-sale-protected>
    <SaleTag v-if="detail"/>
    <span class="sale-clock" role="timer" aria-live="off">
      <Clock3 aria-hidden="true" />{{ t('timedOffer.left') }}
      <span class="sale-count">
        <span v-if="remaining.days">{{ remaining.days }}{{ t('timedOffer.day') }}</span>
        <template v-for="(part, i) in remaining.parts" :key="i"><span v-if="i">:</span><b>{{ part }}</b></template>
      </span>
    </span>
    <span v-if="saving" class="sale-saved">{{ t('timedOffer.save') }} {{ saving }}</span>
  </div>
</template>
