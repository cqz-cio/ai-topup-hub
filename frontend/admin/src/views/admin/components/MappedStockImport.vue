<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  Check,
  CircleHelp,
  Ban,
  Copy,
  ChevronDown,
  Layers,
  RefreshCw,
  Upload,
  LoaderCircle,
} from 'lucide-vue-next'
import {
  verifyStock,
  importStock,
  listStockTargets,
  type StockTarget,
  type StockResult,
} from '@/api/mappedStock'
import { formatSkuSpecValues } from '@/utils/sku'
import { parseStockCSV } from '@/utils/stockCsv'
import { parseStockInput } from '@/utils/stockSource'
import { mappedStockCopy } from '@/i18n/mappedStock'
import { useAdminAuthStore } from '@/stores/auth'

const { locale } = useI18n()
const copy = computed(() => mappedStockCopy(locale.value))
const auth = useAdminAuthStore()
const provider = ref('')
const targets = ref<StockTarget[]>([])
const productID = ref(0)
const skuID = ref(0)
const catalogLoading = ref(true)
const catalogFailed = ref(false)
const products = computed(() => {
  const list = new Map<number, string>()
  targets.value.forEach((row) => list.set(row.product_id, row.product_name || '#' + row.product_id))
  return list
})
const skus = computed(() => targets.value.filter((row) => row.product_id === productID.value))
const target = computed(() =>
  skus.value.length === 1 ? skus.value[0] : skus.value.find((row) => row.sku_id === skuID.value),
)
watch(
  productID,
  () => {
    skuID.value = 0
  },
  { flush: 'sync' },
)
async function loadTargets() {
  catalogLoading.value = true
  catalogFailed.value = false
  try {
    targets.value = await listStockTargets()
  } catch {
    catalogFailed.value = true
    targets.value = []
  } finally {
    catalogLoading.value = false
  }
}
onMounted(loadTargets)
const raw = ref('')
const editing = ref(false)
const filePicker = ref<HTMLInputElement | null>(null)
type Row = Omit<StockResult, 'state'> & {
  state: StockResult['state'] | 'checking' | 'notSaved'
  suffix: string
  checkedAt?: number
  error?: string
}
const rows = ref<Row[]>([])
const error = ref('')
const saving = ref(false)
const checking = ref(false)
let revision = 0
let batch = ''
let timer: ReturnType<typeof setTimeout>
const inputBatch = computed(() => parseStockInput(raw.value))
const lines = computed(() => inputBatch.value.codes)
const ready = computed(() => rows.value.filter((r) => r.state === 'ready' || r.state === 'notSaved'))
const imported = computed(() => rows.value.filter((r) => r.state === 'imported' || r.state === 'held').length)
const skipped = computed(
  () => rows.value.filter((r) => !['ready', 'checking', 'notSaved', 'imported', 'held'].includes(r.state)).length,
)
const display = computed(() =>
  editing.value ? raw.value : lines.value.map((code) => '•••• ' + code.slice(-4)).join('\n'),
)
const mayImport = computed(() => auth.hasPermission('POST:/admin/card-secrets/paiplus/stock-import'))
const busyIcon = (state: Row['state']) =>
  state === 'checking'
    ? LoaderCircle
    : state === 'used' || state === 'invalid'
      ? Ban
      : state === 'duplicate'
        ? Copy
        : state === 'ready' || state === 'imported'
          ? Check
          : CircleHelp
const stateClass = (state: Row['state']) =>
  ['ready', 'imported'].includes(state)
    ? 'ok'
    : ['used', 'invalid', 'mismatch'].includes(state)
      ? 'used'
      : ['duplicate', 'checking'].includes(state)
        ? 'known'
        : 'unknown'
function reason(row: Row) {
  if (row.error) return row.error
  if (row.state === 'held') return copy.value.holdHelp
  if (row.state === 'review') return copy.value.unverified
  if (row.state === 'duplicate') return copy.value.already
  if (row.state === 'ready') return row.manual_plan ? copy.value.assigned : copy.value.unused
  if (row.state === 'used') return copy.value.usedHelp
  return ''
}
function schedule() {
  const version = ++revision
  clearTimeout(timer)
  rows.value = []
  error.value = ''
  checking.value = false
  const selected = target.value
  const input = inputBatch.value
  if (input.invalidSite || (provider.value && input.provider && provider.value !== input.provider)) {
    error.value = copy.value.sourceMismatch
    return
  }
  if (!selected || !provider.value || !lines.value.length) return
  if (lines.value.length > 100) {
    error.value = copy.value.limit
    return
  }
  checking.value = true
  batch = Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) =>
    byte.toString(16).padStart(2, '0'),
  ).join('')
  timer = setTimeout(() => {
    void verify(version, selected)
  }, 500)
}
watch(
  [provider, raw, target],
  ([site, codes, selected], [previousSite, previousCodes, previousTarget]) => {
    if (imported.value) {
      rows.value = []
      if (codes !== previousCodes || selected !== previousTarget) provider.value = ''
      if (site !== previousSite || selected !== previousTarget) raw.value = ''
    }
    schedule()
  },
  { flush: 'sync' },
)
onBeforeUnmount(() => {
  ++revision
  clearTimeout(timer)
})
async function verify(version: number, selected: StockTarget) {
  if (version !== revision) return
  const codes = [...lines.value],
    station = provider.value
  const seen = new Set<string>()
  rows.value = codes.map((code) => {
    const duplicate = seen.has(code)
    seen.add(code)
    return { suffix: code.slice(-4), state: duplicate ? 'duplicate' : 'checking' }
  })
  let next = 0
  async function worker() {
    while (version === revision && next < codes.length) {
      const i = next++,
        code = codes[i]!,
        row = rows.value[i]!
      if (row.state !== 'checking') continue
      let result: StockResult
      try {
        result = await verifyStock(station, code, selected)
        if (
          result.state === 'ready' &&
          (!result.ticket ||
            result.target?.product_id !== selected.product_id ||
            result.target?.sku_id !== selected.sku_id ||
            result.target?.sku_code !== selected.sku_code)
        ) {
          result = { state: 'mismatch', plan: result.plan, variant: result.variant }
        }
      } catch {
        result = { state: 'unavailable' }
      }
      if (version !== revision) return
      rows.value[i] = { ...result, suffix: row.suffix, checkedAt: Date.now() }
    }
  }
  await Promise.all([worker(), worker()])
  if (version === revision) checking.value = false
}
async function readFile(event: Event) {
  const element = event.target as HTMLInputElement,
    file = element.files?.[0]
  element.value = ''
  if (!file) return
  if (imported.value) {
    rows.value = []
    provider.value = ''
  }
  const version = ++revision
  clearTimeout(timer)
  rows.value = []
  checking.value = false
  error.value = ''
  if (file.size > 131072) {
    error.value = copy.value.tooBig
    return
  }
  try {
    const codes = parseStockCSV(await file.text())
    if (version !== revision) return
    if (parseStockInput(codes.join('\n')).codes.length > 100) {
      error.value = copy.value.limit
      return
    }
    editing.value = false
    if (raw.value === codes.join('\n')) schedule()
    else raw.value = codes.join('\n')
  } catch {
    if (version === revision) error.value = copy.value.badCSV
  }
}
async function commit() {
  const selected = target.value
  if (!selected || saving.value || checking.value || !mayImport.value || !ready.value.length) return
  const version = revision,
    requestId = batch
  saving.value = true
  editing.value = false
  try {
    for (const row of [...ready.value]) {
      if (version !== revision) break
      try {
        // A slow batch or an operator pause can outlast the issuer's five-minute proof.
        if (Date.now() - (row.checkedAt ?? 0) > 240000) {
          const code = lines.value[rows.value.indexOf(row)]
          if (!code) continue
          const refreshed = await verifyStock(provider.value, code, selected)
          if (version !== revision) break
          if (
            refreshed.state !== 'ready' ||
            !refreshed.ticket ||
            refreshed.target?.sku_code !== selected.sku_code ||
            refreshed.target?.sku_id !== row.target?.sku_id ||
            refreshed.target?.product_id !== row.target?.product_id
          ) {
            Object.assign(row, { ticket: undefined, target: undefined, error: undefined }, refreshed, {
              state: refreshed.state === 'ready' ? 'review' : refreshed.state,
            })
            continue
          }
          row.ticket = refreshed.ticket
          row.manual_plan = refreshed.manual_plan
          row.checkedAt = Date.now()
        }
        const result = await importStock({ ...row, state: 'ready' }, requestId)
        if (version !== revision) break
        row.state = result.state
        row.error = undefined
        row.ticket = undefined
      } catch {
        if (version !== revision) break
        row.state = 'notSaved'
        row.error = copy.value.retry
      }
    }
  } finally {
    saving.value = false
  }
}
</script>
<template>
  <section class="mapping-preview" :aria-label="copy.mapping">
    <section class="panel input-panel">
      <div class="panel-head">
        <div>
          <h2>{{ copy.enter }}</h2>
          <p class="quiet">{{ copy.hint }}</p>
        </div>
        <button type="button" class="outline" :disabled="saving" @click="filePicker?.click()">
          <Upload class="ico" />{{ copy.csv }}
        </button>
        <input ref="filePicker" type="file" accept=".csv,text/csv" class="hidden" @change="readFile" />
      </div>
      <div class="targets">
        <div>
          <label class="field-label" for="mapped-product">{{ copy.saleProduct }}</label>
          <div class="field-wrap">
            <select
              id="mapped-product"
              v-model.number="productID"
              :disabled="saving || catalogLoading || !products.size"
            >
              <option :value="0" disabled>{{ copy.chooseProduct }}</option>
              <option v-for="[id, name] in products" :key="id" :value="id">
                {{ name }} · #{{ id }}
              </option></select
            ><ChevronDown class="ico" />
          </div>
          <p v-if="catalogFailed" class="field-note" role="alert">
            {{ copy.catalogError }}
            <button type="button" class="underline" @click="loadTargets">{{ copy.retry }}</button>
          </p>
          <p v-else-if="!catalogLoading && !products.size" class="field-note">{{ copy.noProducts }}</p>
        </div>
        <div v-if="skus.length">
          <label class="field-label" for="mapped-sku">{{ copy.sku }}</label>
          <div class="field-wrap">
            <select
              id="mapped-sku"
              :value="target?.sku_id || 0"
              :disabled="saving || skus.length === 1"
              @change="skuID = Number(($event.target as HTMLSelectElement).value)"
            >
              <option :value="0" disabled>{{ copy.chooseSku }}</option>
              <option v-for="row in skus" :key="row.sku_id" :value="row.sku_id">
                {{ [formatSkuSpecValues(row.spec_values, locale), row.sku_code].filter(Boolean).join(' · ') }}
              </option></select
            ><ChevronDown class="ico" />
          </div>
        </div>
      </div>
      <div class="inputs">
        <div>
          <label class="field-label" for="mapped-provider">{{ copy.provider }}</label>
          <div class="field-wrap">
            <select id="mapped-provider" v-model="provider" required :disabled="saving">
              <option value="" disabled>{{ copy.chooseProvider }}</option>
              <option value="legacy">{{ copy.legacy }}</option>
              <option value="wudi">{{ copy.wudi }}</option></select
            ><ChevronDown class="ico" />
          </div>
          <p class="field-note">{{ provider === 'legacy' ? copy.holdHelp : copy.oneProvider }}</p>
        </div>
        <div>
          <label class="field-label" for="mapped-codes"
            >{{ copy.codes }}
            <small v-if="lines.length && !editing"
              >{{ lines.length }} {{ copy.unit }} · {{ copy.masked }}</small
            ></label
          >
          <textarea
            id="mapped-codes"
            :value="display"
            class="masked-input"
            :placeholder="copy.placeholder"
            :disabled="saving"
            spellcheck="false"
            autocomplete="off"
            autocapitalize="off"
            rows="5"
            maxlength="131072"
            @focus="editing = true"
            @blur="editing = false"
            @input="raw = ($event.target as HTMLTextAreaElement).value"
          ></textarea>
          <p v-if="error" role="alert" class="field-note text-destructive">{{ error }}</p>
        </div>
      </div>
    </section>
    <section class="panel results">
      <div class="panel-head results-head">
        <div>
          <h2>{{ copy.results }}</h2>
          <div v-if="rows.length" class="quiet summary" aria-live="polite">
            <span>{{ copy.count }} {{ rows.length }} {{ copy.unit }}</span
            ><span class="dot">·</span
            ><span class="good-count">{{ ready.length }} {{ copy.unit }}{{ copy.readyCount }}</span
            ><span class="dot">·</span><span>{{ skipped }} {{ copy.unit }}{{ copy.skipped }}</span
            ><span v-if="imported">· {{ imported }} {{ copy.unit }}{{ copy.recorded }}</span>
          </div>
        </div>
        <button
          type="button"
          class="outline"
          :disabled="saving || checking || !target || !provider || !lines.length"
          @click="schedule"
        >
          <RefreshCw class="ico" />{{ copy.retry }}
        </button>
      </div>
      <div v-if="rows.length" role="table" :aria-label="copy.results">
        <div role="row" class="grid-row grid-head">
          <div
            v-for="heading in [copy.codes, copy.plan, copy.product, copy.state]"
            :key="heading"
            role="columnheader"
          >
            {{ heading }}
          </div>
        </div>
        <div v-for="(row, index) in rows" :key="index" class="grid-row" role="row">
          <div role="cell" class="card-code code">•••• {{ row.suffix }}</div>
          <div role="cell" class="value plan" :data-mobile="copy.shortPlan">
            {{ row.plan || (row.manual_plan ? copy.manualPlan : '—')
            }}<span v-if="row.variant" class="detail">{{ row.variant }}</span>
          </div>
          <div role="cell" class="value product" :data-mobile="copy.shortProduct">
            {{ row.target?.product_name || '—'
            }}<span v-if="row.target" class="detail">SKU {{ row.target.sku_code }}</span>
          </div>
          <div role="cell" class="state">
            <span class="status" :class="stateClass(row.state)"
              ><component :is="busyIcon(row.state)" class="ico" />{{ copy[row.state] }}</span
            ><span v-if="reason(row)" class="detail">{{ reason(row) }}</span>
          </div>
        </div>
      </div>
      <p v-else class="empty-result">{{ checking ? copy.checking : copy.empty }}</p>
      <div class="actions">
        <div>
          <div class="format">{{ copy.format }}　<code>PAIPLUS-XXXXXXXXXX-XXXXXXXXXX</code></div>
          <p class="quiet">{{ provider === 'legacy' ? copy.holdHelp : copy.delivery }}</p>
        </div>
        <button
          v-if="mayImport"
          type="button"
          class="primary"
          :disabled="saving || checking || !ready.length"
          @click="commit"
        >
          <Layers class="ico" />{{ saving ? copy.importing : copy.commit }}（{{ ready.length }}
          {{ copy.unit }}）
        </button>
      </div>
    </section>
  </section>
</template>

<style scoped>
.mapping-preview {
  --rule: #e4e4e7;
  --secondary: #62636e;
  --ink: #18181b;
  color: var(--ink);
  font-size: 14px;
}
.mapping-preview *,
.mapping-preview *::before,
.mapping-preview *::after {
  box-sizing: border-box;
}
.mapping-preview button,
.mapping-preview select,
.mapping-preview textarea {
  font: inherit;
}
.mapping-preview .ico {
  width: 16px;
  height: 16px;
  flex-shrink: 0;
  display: inline-block;
}
.mapping-preview .panel {
  margin-top: 18px;
  border: 1px solid var(--rule);
  border-radius: 12px;
  background: #fff;
  box-shadow: 0 1px 2px #18181b0c;
}
.mapping-preview .panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.mapping-preview h2 {
  font-size: 18px;
  line-height: 26px;
  color: #111113;
  font-weight: 600;
  margin: 0;
}
.mapping-preview .quiet {
  color: var(--secondary);
  font-size: 13px;
  line-height: 21px;
  margin: 3px 0 0;
}
.mapping-preview .input-panel {
  padding: 17px 20px 19px;
}
.mapping-preview .outline,
.mapping-preview .primary {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  min-height: 36px;
  white-space: nowrap;
  padding: 7px 13px;
  border: 1px solid var(--rule);
  border-radius: 6px;
  background: #fff;
  color: var(--ink);
  font-size: 13px;
  line-height: 20px;
  font-weight: 500;
  box-shadow: 0 1px 2px #18181b10;
}
.mapping-preview .targets {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 250px), 1fr));
  gap: 12px;
  margin-top: 15px;
}
.mapping-preview .inputs {
  display: grid;
  grid-template-columns: minmax(180px, 0.34fr) minmax(0, 1fr);
  gap: 24px;
  margin-top: 15px;
}
.mapping-preview .field-label {
  display: flex;
  align-items: center;
  justify-content: space-between;
  color: #303035;
  font-weight: 500;
  font-size: 13px;
  line-height: 19px;
  margin-bottom: 6px;
}
.mapping-preview .field-wrap {
  position: relative;
}
.mapping-preview .field-wrap select {
  width: 100%;
  appearance: none;
  border: 1px solid #dcdce1;
  border-radius: 6px;
  background: #fff;
  height: 38px;
  padding: 0 36px 0 12px;
  box-shadow: 0 1px 2px #18181b09;
}
.mapping-preview .field-wrap .ico {
  position: absolute;
  right: 12px;
  top: 11px;
  color: #797982;
  pointer-events: none;
}
.mapping-preview .field-note {
  font-size: 12px;
  line-height: 18px;
  color: var(--secondary);
  margin: 7px 0 0;
}
.mapping-preview .field-label small {
  font-size: 12px;
  font-weight: 400;
  color: var(--secondary);
}
.mapping-preview .masked-input {
  display: block;
  border: 1px solid #dcdce1;
  border-radius: 6px;
  width: 100%;
  height: 98px;
  resize: none;
  box-shadow: 0 1px 2px #18181b09;
  background: #fff;
  padding: 7px 12px;
  color: #404149;
  font:
    12px/16px Consolas,
    'Courier New',
    monospace;
}
.mapping-preview .outline:not(:focus-visible) {
  outline: 0;
}
.mapping-preview .results {
  overflow: hidden;
}
.mapping-preview .results-head {
  padding: 16px 20px 14px;
}
.mapping-preview .summary {
  display: flex;
  flex-wrap: wrap;
  gap: 7px;
  align-items: center;
}
.mapping-preview .summary .dot {
  color: #9a9aa3;
}
.mapping-preview .good-count {
  color: #176448;
  font-weight: 500;
}
.mapping-preview .grid-row {
  display: grid;
  grid-template-columns: 16% 25% 40% 19%;
  align-items: center;
  padding: 9px 20px;
  min-height: 51px;
  border-top: 1px solid #eeeeef;
  gap: 0;
}
.mapping-preview .grid-row > div {
  min-width: 0;
  padding-right: 12px;
}
.mapping-preview .grid-row > div:last-child {
  padding-right: 0;
}
.mapping-preview .grid-head {
  min-height: 34px;
  background: #fafafa;
  color: #63636c;
  font-size: 12px;
  font-weight: 500;
  padding-top: 7px;
  padding-bottom: 7px;
  border-top-color: var(--rule);
}
.mapping-preview .code {
  font:
    13px/20px Consolas,
    'Courier New',
    monospace;
  letter-spacing: 0.3px;
}
.mapping-preview .value {
  font-size: 13px;
  line-height: 19px;
  color: #242429;
}
.mapping-preview .detail {
  display: block;
  margin-top: 2px;
  color: var(--secondary);
  font-size: 12px;
  line-height: 16px;
}
.mapping-preview .blank {
  color: #8a8a94;
}
.mapping-preview .status {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  vertical-align: middle;
  font-size: 12px;
  font-weight: 500;
  line-height: 18px;
  padding: 1px 7px;
  border: 1px solid transparent;
  border-radius: 5px;
}
.mapping-preview .status .ico {
  width: 13px;
  height: 13px;
}
.mapping-preview .ok {
  color: #176144;
  border-color: #cde9d9;
  background: #f0f9f3;
}
.mapping-preview .used {
  color: #963c39;
  border-color: #f0d4d1;
  background: #fcf4f3;
}
.mapping-preview .unknown {
  color: #845413;
  border-color: #edddba;
  background: #fdf8ec;
}
.mapping-preview .known {
  color: #52525c;
  border-color: #dedee3;
  background: #f5f5f6;
}
.mapping-preview .actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  background: #fafafa;
  border-top: 1px solid var(--rule);
  padding: 14px 20px;
}
.mapping-preview .actions .format {
  font-size: 12px;
  color: var(--secondary);
}
.mapping-preview .format code {
  color: #34343a;
  font-family: Consolas, 'Courier New', monospace;
  font-size: 12px;
}
.mapping-preview .actions .quiet {
  font-size: 12px;
  line-height: 18px;
  margin-top: 3px;
}
.mapping-preview .primary {
  background: #19191c;
  color: white;
  border-color: #19191c;
  font-size: 14px;
  padding: 8px 16px;
}
@media (max-width: 760px) {
  .mapping-preview .input-panel {
    padding: 14px;
  }
  .mapping-preview .inputs {
    grid-template-columns: 1fr;
    gap: 12px;
  }
  .mapping-preview .results-head {
    padding: 14px;
  }
  .mapping-preview .grid-head {
    display: none;
  }
  .mapping-preview .grid-row:not(.grid-head) {
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 5px 10px;
    padding: 12px 14px;
  }
  .mapping-preview .grid-row .card-code {
    grid-area: 1 / 1;
  }
  .mapping-preview .grid-row .plan {
    grid-area: 2 / 1 / auto / 3;
    padding-right: 0;
  }
  .mapping-preview .grid-row .product {
    grid-area: 3 / 1 / auto / 3;
    padding-right: 0;
  }
  .mapping-preview .grid-row .state {
    grid-area: 1 / 2;
    text-align: right;
  }
  .mapping-preview .grid-row .state .detail {
    max-width: 40vw;
    overflow-wrap: anywhere;
  }
  .mapping-preview .plan::before,
  .mapping-preview .product::before {
    content: attr(data-mobile);
    color: var(--secondary);
    font-size: 12px;
    display: inline-block;
    margin-right: 6px;
  }
  .mapping-preview .plan .detail,
  .mapping-preview .product .detail {
    display: inline;
    margin-left: 5px;
  }
  .mapping-preview .actions {
    align-items: stretch;
    flex-direction: column;
    gap: 10px;
    padding: 14px;
  }
  .mapping-preview .panel {
    margin-top: 14px;
  }
  .mapping-preview .outline {
    padding: 5px 9px;
    min-height: 32px;
  }
}
.mapping-preview button:not(:disabled),
.mapping-preview select:not(:disabled) {
  cursor: pointer;
}
.mapping-preview button:disabled {
  cursor: default;
  opacity: 0.5;
}
.mapping-preview .empty-result {
  padding: 22px 20px;
  border-top: 1px solid var(--rule);
  color: var(--secondary);
  font-size: 13px;
}
.mapping-preview .field-note[role='alert'] {
  color: var(--destructive, #a53633);
}
:global(.dark) .mapping-preview {
  --rule: #39393e;
  --secondary: #b4b4bd;
  --ink: #ececf0;
}
:global(.dark) .mapping-preview :is(.panel, .outline, .masked-input, select) {
  background: #202025;
  color: var(--ink);
  border-color: var(--rule);
}
:global(.dark) .mapping-preview :is(h2, .field-label, .value, .format code) {
  color: var(--ink);
}
:global(.dark) .mapping-preview :is(.actions, .grid-head) {
  background: #28282d;
}
:global(.dark) .mapping-preview .grid-row {
  border-color: var(--rule);
}
:global(.dark) .mapping-preview .primary {
  background: #eeeef2;
  color: #18181b;
}
</style>
