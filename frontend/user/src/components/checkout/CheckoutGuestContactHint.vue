<script setup lang="ts">
import { useI18n } from 'vue-i18n'

const { t, locale } = useI18n()
</script>

<template>
  <p
    id="checkout-guest-contact-hint"
    class="flex flex-col flex-wrap text-[13px] font-normal leading-5 text-destructive sm:flex-row"
    :class="{ 'sm:gap-x-1': locale === 'en-US' }"
  >
    <span>{{ t('checkout.guestContactHint.email') }}</span>
    <span>{{ t('checkout.guestContactHint.password') }}</span>
  </p>
</template>
