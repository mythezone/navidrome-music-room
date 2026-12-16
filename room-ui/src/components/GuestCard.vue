<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoomStore } from '../stores/room'
import { useI18n } from '../lib/i18n'
import RoomDialog from './RoomDialog.vue'
const store = useRoomStore()
const { t } = useI18n()
const name = ref('')
const saving = ref(false)
const welcome = computed(() => store.guestCard === 'welcome')
watch(() => store.guestCard, open => { if (open) name.value = store.session?.guest?.displayName || '' }, { immediate: true })
async function submit(): Promise<void> {
  if (saving.value || !name.value.trim()) return
  saving.value = true
  try {
    if (!await store.renameGuest(name.value)) return
    // The click that closes the welcome card is the gesture browsers need to play audio.
    if (welcome.value) void store.startListening()
    store.closeGuestCard()
  } finally { saving.value = false }
}
</script>
<template>
  <RoomDialog :open="Boolean(store.guestCard)" :title="welcome ? t('guestWelcomeTitle', { room: store.room?.name || '' }) : t('guestName')" @close="store.closeGuestCard">
    <form class="dialog-form" @submit.prevent="submit">
      <p v-if="welcome">{{ t('guestWelcomeHint', { name: store.session?.guest?.invitedByName || store.session?.guest?.invitedBy || '' }) }}</p>
      <label>{{ t('guestName') }}<input v-model="name" maxlength="32" autocomplete="nickname" required /></label>
      <p v-if="store.error" class="media-error" role="alert">{{ store.error }}</p>
      <div class="dialog-actions">
        <button v-if="welcome" type="button" class="text-link" @click="store.signInInstead">{{ t('guestMemberLogin') }}</button>
        <button class="primary-button" :disabled="saving || !name.trim()">{{ t(saving ? 'loading' : welcome ? 'listen' : 'save') }}</button>
      </div>
    </form>
  </RoomDialog>
</template>
