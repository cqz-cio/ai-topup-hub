<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { mountFormVerification } from '../../../../shared/turnstile'

const props = defineProps<{ modelValue?: string; siteKey: string; action?: string }>()
const emit = defineEmits<{ (event: 'update:modelValue', value: string): void }>()
const containerRef = ref<HTMLElement | null>(null)
let widget: ReturnType<typeof mountFormVerification> | undefined

function mount() {
  widget?.destroy()
  if (containerRef.value) {
    widget = mountFormVerification(containerRef.value, props.siteKey, props.action,
      token => emit('update:modelValue', token))
  }
}

onMounted(mount)
watch(() => [props.siteKey, props.action], mount)
onBeforeUnmount(() => widget?.destroy())
defineExpose({ reset: () => widget?.reset() })
</script>

<template>
  <div ref="containerRef" class="min-h-[65px]"></div>
</template>
