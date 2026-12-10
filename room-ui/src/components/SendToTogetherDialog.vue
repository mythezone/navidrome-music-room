<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import RoomDialog from './RoomDialog.vue'
import { useRoomStore } from '../stores/room'
import { useI18n } from '../lib/i18n'

const store = useRoomStore()
const { t } = useI18n()

const selectedRoomID = ref('')
const comment = ref('')
const alsoChat = ref(true)
const switchAfterSend = ref(false)
const sending = ref(false)

const target = computed(() => store.sendDialogTarget)
const targetTitle = computed(() => {
  if (!target.value) return ''
  if (target.value.kind === 'track') return target.value.song.title
  if (target.value.kind === 'album') return target.value.album.name
  return target.value.playlist.name
})
const targetSubtitle = computed(() => {
  if (!target.value) return ''
  if (target.value.kind === 'track') {
    return [target.value.song.artist || t('unknownArtist'), target.value.song.album || t('unknownAlbum')]
      .filter(Boolean)
      .join(' · ')
  }
  if (target.value.kind === 'album') return target.value.album.artist || t('unknownArtist')
  return t('tracksCount', { count: target.value.playlist.songCount || target.value.playlist.entry?.length || 0 })
})

watch(
  target,
  (next) => {
    if (!next) return
    comment.value = ''
    alsoChat.value = true
    switchAfterSend.value = false
    if (!store.soloOnlySession && store.roomID && store.room?.status === 'open') {
      selectedRoomID.value = store.roomID
    } else if (store.openRooms.length) {
      selectedRoomID.value = store.openRooms[0].roomID
    } else {
      selectedRoomID.value = ''
    }
  },
  { immediate: true },
)

async function submit(): Promise<void> {
  if (!target.value || sending.value || !selectedRoomID.value) return
  sending.value = true
  try {
    await store.sendToTogether(target.value, {
      targetRoomID: selectedRoomID.value,
      comment: comment.value,
      alsoChat: alsoChat.value,
      switchAfterSend: switchAfterSend.value,
    })
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <RoomDialog :open="Boolean(target)" :title="t('sendToTogetherTitle')" @close="store.closeSendToTogether()">
    <div v-if="target" class="send-together-preview">
      <strong>{{ targetTitle }}</strong>
      <small>{{ targetSubtitle }}</small>
    </div>

    <form v-if="store.openRooms.length || (!store.soloOnlySession && store.room?.status === 'open')" class="dialog-form" @submit.prevent="submit">
      <label v-if="store.openRooms.length > 1 || (store.soloOnlySession && store.openRooms.length >= 1)">
        {{ t('targetRoom') }}
        <select v-model="selectedRoomID" data-testid="send-together-room-select">
          <option v-for="room in store.openRooms" :key="room.roomID" :value="room.roomID">
            {{ room.name }} ({{ t('onlineCount', { count: room.onlineCount }) }})
          </option>
        </select>
      </label>

      <label>
        {{ t('recommendNotePlaceholder') }}
        <textarea
          v-model="comment"
          rows="2"
          maxlength="400"
          :placeholder="t('recommendNotePlaceholder')"
          data-testid="send-together-note"
        />
      </label>

      <label class="toggle-label">
        <input v-model="alsoChat" type="checkbox" />
        {{ t('alsoShareToChat') }}
      </label>

      <label class="toggle-label">
        <input v-model="switchAfterSend" type="checkbox" />
        {{ t('switchToTogetherAfterSend') }}
      </label>

      <div class="dialog-actions">
        <button type="button" class="secondary-button" @click="store.closeSendToTogether()">
          {{ t('cancel') }}
        </button>
        <button
          type="submit"
          class="primary-button"
          :disabled="sending || store.busy || !selectedRoomID"
          data-testid="send-together-submit"
        >
          <i aria-hidden="true" class="mdi mdi-send-check-outline" />
          {{ t('confirmSendToTogether') }}
        </button>
      </div>
    </form>

    <div v-else class="panel-empty compact-empty">
      <i aria-hidden="true" class="mdi mdi-radio-off" />
      <p>{{ t('noOpenRooms') }}</p>
      <button type="button" class="secondary-button" @click="store.closeSendToTogether()">
        {{ t('close') }}
      </button>
    </div>
  </RoomDialog>
</template>
