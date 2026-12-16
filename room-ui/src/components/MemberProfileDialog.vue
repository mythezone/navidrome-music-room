<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import RoomDialog from './RoomDialog.vue'
import { useRoomStore } from '../stores/room'
import { useI18n } from '../lib/i18n'
import type { MemberProfile } from '../types'
const store = useRoomStore()
const { t, errorText } = useI18n()
const profile = ref<MemberProfile>()
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const own = computed(() => store.sameUser(store.profileUsername))
const liveMember = computed(() => store.members.find((m) => m.username.toLowerCase() === (store.profileUsername || '').toLowerCase()) || null)
const progress = computed(() => {
  if (!profile.value) return 0
  if (profile.value.level.level >= 10) return 100
  const start = profile.value.level.currentThresholdMinutes || 0
  return Math.max(0, Math.min(100, (profile.value.level.effectiveMinutes - start) / Math.max(1, profile.value.level.nextThresholdMinutes - start) * 100))
})
let request = 0
watch(() => store.profileUsername, async username => {
  const current = ++request
  profile.value = undefined
  error.value = ''
  if (!username) return
  loading.value = true
  try { const result = await store.memberProfile(username); if (current === request) profile.value = result }
  catch (cause) { if (current === request) error.value = errorText(cause) }
  finally { if (current === request) loading.value = false }
})
async function select(id: string): Promise<void> {
  if (!profile.value || saving.value || !own.value) return
  saving.value = true
  try { await store.selectBadge(id); profile.value.selectedBadgeID = id }
  catch (cause) { error.value = errorText(cause) }
  finally { saving.value = false }
}
function leave(): void { if (window.confirm(t('confirmLeave'))) void store.leaveRoom() }
</script>
<template>
  <RoomDialog :open="!!store.profileUsername" :title="t('profile')" @close="store.profileUsername = ''">
    <div v-if="loading" class="panel-loading">{{ t('loading') }}</div>
    <p v-if="error" class="media-error" role="alert">{{ error }}</p>
    <template v-if="profile">
      <div class="profile-identity">
        <span class="profile-avatar">{{ (profile.displayName || profile.username).slice(0, 1).toUpperCase() }}</span>
        <div>
          <h3>{{ profile.displayName || profile.username }}</h3>
          <div class="toolbar">
            <span class="count-pill">{{ t(profile.role) }}</span>
            <span v-if="liveMember?.online" :class="['listening-chip', liveMember.listeningMode === 'solo' ? 'listening-chip--solo' : 'listening-chip--together']">
              <i aria-hidden="true" :class="['mdi', liveMember.listeningMode === 'solo' ? 'mdi-headphones' : 'mdi-account-music-outline']" />
              {{ t(liveMember.listeningMode === 'solo' ? 'listeningSoloBadge' : 'listeningTogetherBadge') }}
            </span>
          </div>
          <p>{{ t('level', { level: profile.level.level }) }}</p>
        </div>
      </div>
      <div v-if="liveMember?.online && liveMember.listeningMode === 'solo' && liveMember.soloTrack" class="member-solo-card member-solo-card--profile">
        <img v-if="(liveMember.soloTrack.coverArtID) && !store.isGuest" :src="store.coverURL(liveMember.soloTrack.coverArtID, 96)" alt="" />
        <span v-else class="mini-art mini-art--xs"><i aria-hidden="true" class="mdi mdi-music-note" /></span>
        <div class="member-solo-card__meta">
          <button type="button" class="text-link member-solo-card__title" @click="store.actOnMemberTrack(liveMember.soloTrack)">
            <i aria-hidden="true" :class="['mdi', liveMember.listeningStatus === 'paused' ? 'mdi-pause-circle-outline' : 'mdi-play-circle-outline']" />
            {{ liveMember.soloTrack.title }}
          </button>
          <small class="member-solo-card__links">
            <button type="button" class="catalog-metadata-link" @click="store.navigateArtist(liveMember.soloTrack.artist, liveMember.soloTrack.artistID)">
              {{ liveMember.soloTrack.artist }}
            </button>
            <template v-if="liveMember.soloTrack.album">
              ·
              <button type="button" class="catalog-metadata-link" @click="store.navigateAlbum(liveMember.soloTrack.album, liveMember.soloTrack.albumID)">
                {{ liveMember.soloTrack.album }}
              </button>
            </template>
          </small>
        </div>
        <div class="member-solo-card__actions">
          <button type="button" class="secondary-button compact" @click="store.actOnMemberTrack(liveMember.soloTrack, 'solo')">{{ t('playSameSolo') }}</button>
          <button type="button" class="secondary-button compact" :disabled="store.busy" @click="store.actOnMemberTrack(liveMember.soloTrack, 'room')">{{ t('queueSameToRoom') }}</button>
        </div>
      </div>
      <progress class="level-progress" :value="progress" max="100" :aria-label="t('level', { level: profile.level.level })" /><p>{{ t(profile.level.level >= 10 ? 'maxLevel' : 'nextLevel', { count: Math.max(0, Math.ceil(profile.level.nextThresholdMinutes - profile.level.effectiveMinutes)) }) }}</p>
      <div class="stat-grid"><div><strong>{{ profile.stats.listenedCount }}</strong><span>{{ t('listened') }}</span></div><div><strong>{{ profile.stats.requestedCount }}</strong><span>{{ t('requested') }}</span></div><div><strong>{{ profile.stats.chatCount }}</strong><span>{{ t('chatCount') }}</span></div><div><strong>{{ t('minutes', { count: Math.floor(profile.stats.staySeconds / 60) }) }}</strong><span>{{ t('stayTime') }}</span></div></div>
      <h3>{{ t('badges') }}</h3><div class="badge-grid"><button v-for="badge in profile.badges || []" :key="badge.badgeID" :class="['badge-card', { selected: profile.selectedBadgeID === badge.badgeID }]" :disabled="!own || !badge.unlocked || saving" :aria-pressed="profile.selectedBadgeID === badge.badgeID" @click="select(profile.selectedBadgeID === badge.badgeID ? '' : badge.badgeID)"><span class="badge-emoji">{{ '🏅' }}</span><strong>{{ t(`badge.${badge.kind}`, { count: badge.target }) }}<span v-if="badge.subject"> · {{ badge.subject }}</span></strong><small>{{ t(badge.unlocked ? 'unlocked' : 'locked') }} · {{ badge.count }} / {{ badge.target }}</small><progress :value="badge.count" :max="Math.max(1, badge.target)" :aria-label="t('badges')" /></button></div>
      <button v-if="own && profile.selectedBadgeID" class="text-link" :disabled="saving" @click="select('')">{{ t('clearBadge') }}</button>
      <div class="dialog-actions"><button class="secondary-button" @click="store.suggestUserToChat(profile)">{{ t('mention') }}</button><button v-if="own && profile.role !== 'owner'" class="secondary-button danger" @click="leave">{{ t('leave') }}</button></div>
    </template>
  </RoomDialog>
</template>
