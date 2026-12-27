<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Check, ChevronDown, Search } from 'lucide-vue-next'
import { ListboxContent, ListboxFilter, ListboxItem, ListboxItemIndicator, ListboxRoot } from 'reka-ui'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'

const { t } = useI18n()
const props = defineProps<{ domains: string[]; invalid: boolean }>()
const selected = defineModel<string>({ required: true })
const open = ref(false)
const query = ref('')
const listId = useId()

watch(open, (visible) => {
  if (visible) query.value = ''
})

const matches = computed(() => {
  const term = query.value.trim().replace(/^@/, '').toLowerCase()
  return props.domains.filter(domain => domain.includes(term))
})
</script>

<template>
  <Popover v-model:open="open">
    <PopoverTrigger
      role="combobox"
      :aria-label="t('auth.register.emailDomainSearch') + ' @' + selected"
      :aria-invalid="invalid"
      class="flex h-11 w-full min-w-0 items-center justify-between gap-2 rounded-md border border-input bg-transparent px-3 text-sm shadow-sm outline-none focus-visible:ring-1 focus-visible:ring-ring"
      :class="{ 'ring-2 ring-destructive/50': invalid }"
      @keydown.down.prevent="open = true"
    >
      <span class="truncate">@{{ selected }}</span>
      <ChevronDown class="size-4 shrink-0 opacity-50" aria-hidden="true" />
    </PopoverTrigger>
    <PopoverContent
      align="end"
      :collision-padding="8"
      class="flex max-h-[var(--reka-popover-content-available-height)] w-[max(13rem,var(--reka-popover-trigger-width))] max-w-[calc(100vw-1rem)] flex-col overflow-hidden rounded-xl p-0"
    >
      <ListboxRoot
        v-model="selected"
        selection-behavior="replace"
        highlight-on-hover
        class="flex min-h-0 flex-col"
        @update:model-value="open = false"
      >
        <div class="flex shrink-0 items-center gap-2 border-b px-3 text-muted-foreground focus-within:text-foreground">
          <Search class="size-4 shrink-0" aria-hidden="true" />
          <ListboxFilter
            v-model="query"
            auto-focus
            type="search"
            autocomplete="off"
            autocapitalize="none"
            :spellcheck="false"
            :aria-label="t('auth.register.emailDomainSearch')"
            :aria-controls="listId"
            :placeholder="t('auth.register.emailDomainSearch')"
            class="h-11 w-full min-w-0 bg-transparent text-base outline-none placeholder:text-muted-foreground sm:text-sm"
          />
        </div>
        <ListboxContent
          :id="listId"
          :aria-label="t('auth.register.emailDomainSearch')"
          class="max-h-64 overflow-y-auto overscroll-contain p-1 empty:hidden"
        >
          <ListboxItem
            v-for="domain in matches"
            :key="domain"
            :value="domain"
            class="flex cursor-pointer items-center justify-between gap-2 rounded-md px-2 py-2 text-sm outline-none select-none data-[highlighted]:bg-accent data-[highlighted]:text-accent-foreground"
          >
            <span class="break-all">@{{ domain }}</span>
            <ListboxItemIndicator><Check class="size-4" aria-hidden="true" /></ListboxItemIndicator>
          </ListboxItem>
        </ListboxContent>
        <p v-if="!matches.length" role="status" class="px-3 py-4 text-center text-sm text-muted-foreground">
          {{ t('auth.register.emailDomainNoMatch') }}
        </p>
      </ListboxRoot>
    </PopoverContent>
  </Popover>
</template>
