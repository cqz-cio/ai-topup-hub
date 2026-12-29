<script setup lang="ts">
import type { AdminProduct, AdminPromotion } from '@/api/types'
import { saleStatus, salePeriod, saleSummary, moneyText } from '@/utils/marginSale'
import { computed } from 'vue'

const props = defineProps<{
  sale?: AdminPromotion
  product?: AdminProduct
  currency: string
  now: number
  editable: boolean
  mode: 'price' | 'action' | 'quick' | 'detail'
}>()
defineEmits<{ open: [] }>()
const symbol = computed(() => props.currency === 'CNY' ? '¥' : props.currency + ' ')
const summary = computed(() => saleSummary(props.product, props.sale))
const status = computed(() => props.sale && saleStatus(props.sale, props.now))
</script>

<template>
  <div :class="{ 'q-quick': mode === 'quick', 'q-edit': mode === 'detail' }">
    <div v-if="mode === 'detail' || (mode === 'price' && sale)">
      <b v-if="mode === 'detail'">定价促销</b>
      <template v-if="sale">
        <span class="q-state" :class="{ 'q-next': status === '待开始' }">{{ status }}</span>
        <div class="q-money">
          <strong v-if="summary.price">{{ symbol }}{{ moneyText(summary.price) }}</strong>
          <strong v-else>价格待核实</strong>
          <del v-if="summary.price">{{ symbol }}{{ moneyText(summary.retail) }}</del>
        </div>
        <span class="q-period">{{ salePeriod(sale, now) }}</span>
      </template>
      <span v-else class="q-period">暂未设置</span>
    </div>
    <template v-if="mode === 'quick' && sale">
      <span class="q-state" :class="{ 'q-next': status === '待开始' }">{{ status }}</span>
      <b v-if="summary.price">{{ symbol }}{{ moneyText(summary.price) }}</b>
      <b v-else>价格待核实</b>
    </template>
    <button v-if="mode !== 'price'" type="button" :disabled="!editable" class="q-btn" :class="{active: !!sale}" @click="$emit('open')">{{ sale ? '编辑促销' : '设置促销' }}</button>
  </div>
</template>
