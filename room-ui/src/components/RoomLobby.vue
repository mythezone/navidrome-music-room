<script setup lang="ts">
import { computed } from 'vue'
import { useRoomStore } from '../stores/room'
import { useI18n } from '../lib/i18n'
import LanguageSelector from './LanguageSelector.vue'

const store = useRoomStore()
const { t } = useI18n()
const openRooms = computed(() => store.availableRooms.filter((room) => room.status === 'open'))
</script>

<template>
  <main class="state-shell lobby-shell" aria-labelledby="lobby-title">
    <section class="lobby-card">
      <header class="lobby-header">
        <div class="room-identity">
          <div class="room-avatar"><i aria-hidden="true" class="mdi mdi-headphones" /></div>
          <div>
            <h1 id="lobby-title">{{ t('lobbyTitle') }}</h1>
            <p>{{ t('lobbyHint') }}</p>
          </div>
        </div>
        <div class="header-actions">
          <LanguageSelector />
          <button class="icon-button" :aria-label="t('refresh')" :title="t('refresh')" @click="store.refreshAvailableRooms">
            <i aria-hidden="true" class="mdi mdi-refresh" />
          </button>
        </div>
      </header>

      <div v-if="openRooms.length" class="lobby-grid" data-testid="lobby-room-list">
        <article v-for="room in openRooms" :key="room.roomID" class="lobby-room-card">
          <div class="lobby-room-copy">
            <strong>{{ room.name }}</strong>
            <small>
              <span class="connection-dot" />{{ t('onlineCount', { count: room.onlineCount }) }} · {{ room.ownerDisplayName || room.ownerUsername }}
            </small>
          </div>
          <button class="primary-button compact" :disabled="store.busy" @click="store.enterRoom(room.roomID)">
            <i aria-hidden="true" class="mdi mdi-login" />{{ t('enterRoom') }}
          </button>
        </article>
      </div>
      <div v-else class="panel-empty">
        <i aria-hidden="true" class="mdi mdi-radio-off" />
        <h3>{{ t('lobbyEmpty') }}</h3>
      </div>

      <footer class="toolbar lobby-footer">
        <button
          type="button"
          class="primary-button compact"
          :disabled="store.busy"
          data-testid="lobby-start-solo"
          @click="store.startSoloFromLobby()"
        >
          <i aria-hidden="true" class="mdi mdi-headphones" />{{ t('soloFromLobby') }}
        </button>
        <a v-if="store.session?.user.adminRole" class="secondary-button compact" :href="store.adminURL">
          <i aria-hidden="true" class="mdi mdi-shield-crown-outline" />{{ t('adminConsole') }}
        </a>
        <a class="secondary-button compact" href="/app/">
          <i aria-hidden="true" class="mdi mdi-arrow-left" />{{ t('backNavidrome') }}
        </a>
      </footer>
    </section>
  </main>
</template>
