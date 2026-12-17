<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoomStore } from '../stores/room'
import { useI18n } from '../lib/i18n'
import RoomDialog from './RoomDialog.vue'
const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ close: [] }>()
const store = useRoomStore()
const { t, errorText } = useI18n()
const copied = ref(false)
const copiedGuest = ref(false)
const shareURL = computed(() => {
  const url = new URL(window.location.href)
  url.hash = store.invitation ? `invite=${encodeURIComponent(store.invitation)}` : ''
  return url.toString()
})
async function copy(): Promise<void> {
  try { await navigator.clipboard.writeText(shareURL.value); copied.value = true }
  catch (cause) { store.failTransient(cause) }
}
async function copyGuest(): Promise<void> {
  try { await navigator.clipboard.writeText(store.myGuestShareURL); copiedGuest.value = true }
  catch (cause) { store.failTransient(cause) }
}
watch(() => props.open, open => { if (open) { copied.value = false; copiedGuest.value = false; void store.loadGuestLink() } })
</script>
<template>
  <RoomDialog :open="open" :title="t('shareRoom')" @close="emit('close')">
    <p>{{ t(store.invitation ? 'shareInviteHint' : 'shareMemberHint') }}</p>
    <div class="share-link">
      <div class="share-address">{{ shareURL }}</div>
      <button class="secondary-button" @click="copy"><i aria-hidden="true" class="mdi mdi-content-copy" />{{ t(copied ? 'copied' : 'copy') }}</button>
    </div>
    <section v-if="store.myGuestShareURL" class="guest-share">
      <h3>{{ t('guestLinkTitle') }}</h3>
      <p>{{ t('guestInviteHint', { minutes: store.room?.guestIdleMinutes || 10 }) }}</p>
      <div class="share-address">{{ store.myGuestShareURL }}</div>
      <button class="secondary-button" @click="copyGuest"><i aria-hidden="true" class="mdi mdi-content-copy" />{{ t(copiedGuest ? 'copied' : 'copy') }}</button>
    </section>
    <p v-if="store.error" class="media-error" role="alert">{{ errorText(store.errorCode) }}</p><div class="dialog-actions">
      <a v-if="store.canManage && !store.invitation" class="secondary-button" :href="store.adminURL">{{ t('admin') }}</a>
      <a v-if="store.deepLink" class="primary-button" :href="store.deepLink">{{ t('musicMate') }}</a>
    </div>
  </RoomDialog>
</template>
