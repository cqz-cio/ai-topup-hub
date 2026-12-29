<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useAdminAuthStore } from '@/stores/auth'
defineProps<{ address?: string | null }>()
const auth = useAdminAuthStore()
const { t } = useI18n()
</script>
<template>
  <RouterLink v-if="address?.trim() && auth.hasPermission('GET:/admin/ip-bans') && auth.hasPermission('POST:/admin/ip-bans')"
    :to="{ name: 'ip-bans', query: { address } }" class="mt-1 block w-fit text-xs text-muted-foreground underline underline-offset-2 hover:text-foreground">
    {{ t('ipBans.ban') }}
  </RouterLink>
</template>
