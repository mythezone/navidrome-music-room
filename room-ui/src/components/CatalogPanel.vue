<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoomStore } from '../stores/room'
import { useI18n } from '../lib/i18n'
import { formatDuration } from '../lib/sync'
import FavoritesPanel from './FavoritesPanel.vue'
import type { SubsonicAlbum, SubsonicArtist, SubsonicSong } from '../types'

const PAGE_SIZE = 24
const store = useRoomStore()
const { t } = useI18n()

type TabValue = 'albums' | 'songs' | 'artists' | 'playlists' | 'favorites'
const catalogTabs: Array<{ value: TabValue; icon: string }> = [
  { value: 'albums', icon: 'mdi-album' },
  { value: 'songs', icon: 'mdi-music-note' },
  { value: 'artists', icon: 'mdi-account-music-outline' },
  { value: 'playlists', icon: 'mdi-playlist-star' },
  { value: 'favorites', icon: 'mdi-heart-outline' },
]
const smartMixes = [
  { kind: 'recent' as const, label: 'mixRecent', icon: 'mdi-clock-outline' },
  { kind: 'frequent' as const, label: 'mixFrequent', icon: 'mdi-fire' },
  { kind: 'random' as const, label: 'mixRandom', icon: 'mdi-compass-outline' },
] as const

const listRef = ref<HTMLElement | null>(null)
const page = ref(1)
const jumpPage = ref(1)
const luckyMode = ref<TabValue | ''>('')
const luckyIds = ref<Set<string>>(new Set())
const luckySongs = ref<SubsonicSong[]>([])
const luckyLoading = ref(false)
const randomFilling = ref(false)
const dialogPos = ref<{ top: number; left: number } | null>(null)

const queryLower = computed(() => store.catalogQuery.trim().toLowerCase())
const favoritesCount = computed(
  () => store.favorites.songs.length + store.favorites.albums.length + store.favorites.artists.length,
)

const baseAlbums = computed<SubsonicAlbum[]>(() => {
  if (store.catalogMode === 'artist') return store.artistAlbums
  if (store.catalogMode === 'mix') return store.smartMixAlbums
  if (store.catalogMode === 'search' && queryLower.value) return store.catalog.albums
  const full = store.allAlbums.length ? store.allAlbums : store.catalog.albums
  if (!queryLower.value) return full
  return full.filter(
    (album) =>
      album.name.toLowerCase().includes(queryLower.value) ||
      (album.artist || '').toLowerCase().includes(queryLower.value),
  )
})

const filteredAlbums = computed<SubsonicAlbum[]>(() => {
  if (luckyMode.value === 'albums') {
    return baseAlbums.value.filter((album) => luckyIds.value.has(album.id))
  }
  return baseAlbums.value
})

const baseArtists = computed<SubsonicArtist[]>(() => {
  if (store.catalogMode === 'search' && queryLower.value) return store.catalog.artists
  const full = store.allArtists.length ? store.allArtists : store.catalog.artists
  if (!queryLower.value) return full
  return full.filter((artist) => artist.name.toLowerCase().includes(queryLower.value))
})

const filteredArtists = computed<SubsonicArtist[]>(() => {
  if (luckyMode.value === 'artists') {
    return baseArtists.value.filter((artist) => luckyIds.value.has(artist.id))
  }
  return baseArtists.value
})

const isServerPagedSongs = computed(
  () =>
    store.catalogSection === 'songs' &&
    store.catalogMode === 'browse' &&
    !queryLower.value &&
    luckyMode.value !== 'songs' &&
    store.totalSongCount > 0,
)

const localSongsPool = computed<SubsonicSong[]>(() => {
  if (store.catalogPlaylist?.entry) return store.catalogPlaylist.entry
  if (store.catalogMode === 'mix') return store.smartMixSongs
  if (luckyMode.value === 'songs') return luckySongs.value
  if (store.catalogMode === 'search' || queryLower.value) return store.catalog.songs
  return store.songPageItems.length ? store.songPageItems : store.catalog.songs
})

const totalItems = computed(() => {
  if (store.catalogSection === 'albums') return filteredAlbums.value.length
  if (store.catalogSection === 'artists') {
    return store.selectedArtist ? store.artistAlbums.length : filteredArtists.value.length
  }
  if (store.catalogSection === 'songs') {
    return isServerPagedSongs.value ? store.totalSongCount : localSongsPool.value.length
  }
  return 0
})

const pageCount = computed(() => Math.max(1, Math.ceil(totalItems.value / PAGE_SIZE)))
const showPagination = computed(
  () =>
    !['playlists', 'favorites'].includes(store.catalogSection) &&
    totalItems.value > PAGE_SIZE,
)

const pageStart = computed(() => (page.value - 1) * PAGE_SIZE)
const visibleAlbums = computed(() =>
  filteredAlbums.value.slice(pageStart.value, pageStart.value + PAGE_SIZE),
)
const visibleArtistAlbums = computed(() =>
  store.artistAlbums.slice(pageStart.value, pageStart.value + PAGE_SIZE),
)
const visibleArtists = computed(() =>
  filteredArtists.value.slice(pageStart.value, pageStart.value + PAGE_SIZE),
)
const visibleSongs = computed(() => {
  if (isServerPagedSongs.value) return store.songPageItems
  return localSongsPool.value.slice(pageStart.value, pageStart.value + PAGE_SIZE)
})

const paginationTokens = computed<Array<number | '…'>>(() => {
  const total = pageCount.value
  const current = page.value
  if (total <= 7) return Array.from({ length: total }, (_, idx) => idx + 1)
  const items: Array<number | '…'> = [1]
  const start = Math.max(2, current - 1)
  const end = Math.min(total - 1, current + 1)
  if (start > 2) items.push('…')
  for (let p = start; p <= end; p += 1) items.push(p)
  if (end < total - 1) items.push('…')
  items.push(total)
  return items
})

const libraryAlbumTotal = computed(() =>
  Math.max(store.allAlbums.length, store.catalog.albums.length),
)
const librarySongTotal = computed(() =>
  Math.max(store.totalSongCount, store.catalog.songs.length),
)

const albumDialogStyle = computed(() =>
  dialogPos.value
    ? { top: `${dialogPos.value.top}px`, left: `${dialogPos.value.left}px` }
    : undefined,
)

const popoverDuration = computed(() =>
  (store.albumPopover?.song || []).reduce((sum, s) => sum + Number(s.duration || 0), 0) ||
  Number(store.albumPopover?.duration || 0),
)

function artistCover(artist: SubsonicArtist): string {
  const id =
    artist.coverArt ||
    store.artistCoverMap.get(`id:${artist.id}`) ||
    store.artistCoverMap.get(`name:${artist.name.trim().toLowerCase()}`)
  return id ? store.coverURL(id, 320) : ''
}

function selectTab(tab: TabValue): void {
  luckyMode.value = ''
  luckyIds.value = new Set()
  page.value = 1
  jumpPage.value = 1
  store.selectCatalogSection(tab)
  if (tab === 'songs' && isServerPagedSongs.value && store.songPageNumber !== 1) {
    void store.loadSongPage(1, PAGE_SIZE)
  }
  void scrollTop()
}

async function scrollTop(): Promise<void> {
  await nextTick()
  if (listRef.value) listRef.value.scrollTop = 0
}

async function goToPage(target: number): Promise<void> {
  const next = Math.min(pageCount.value, Math.max(1, Math.round(target || 1)))
  page.value = next
  jumpPage.value = next
  if (isServerPagedSongs.value) {
    await store.loadSongPage(next, PAGE_SIZE)
  }
  await scrollTop()
}

function sampleIds(values: string[], limit = 10): Set<string> {
  const pool = [...values]
  for (let i = pool.length - 1; i > 0; i -= 1) {
    const j = Math.floor(Math.random() * (i + 1))
    const tmp = pool[i]
    pool[i] = pool[j]
    pool[j] = tmp
  }
  return new Set(pool.slice(0, limit))
}

async function applyLucky(): Promise<void> {
  const section = store.catalogSection
  if (section === 'playlists' || section === 'favorites') return
  page.value = 1
  jumpPage.value = 1
  if (section === 'albums') {
    const source = store.allAlbums.length ? store.allAlbums : store.catalog.albums
    luckyIds.value = sampleIds(source.map((a) => a.id), 10)
    luckyMode.value = 'albums'
    await scrollTop()
    return
  }
  if (section === 'artists') {
    if (store.selectedArtist) store.returnToCatalog()
    const source = store.allArtists.length ? store.allArtists : store.catalog.artists
    luckyIds.value = sampleIds(source.map((a) => a.id), 10)
    luckyMode.value = 'artists'
    await scrollTop()
    return
  }
  if (section === 'songs') {
    luckyLoading.value = true
    try {
      luckySongs.value = await store.loadRandomLuckySongs(10)
      luckyMode.value = 'songs'
    } finally {
      luckyLoading.value = false
    }
    await scrollTop()
  }
}

function clearLucky(): void {
  luckyMode.value = ''
  luckyIds.value = new Set()
  page.value = 1
  jumpPage.value = 1
  if (isServerPagedSongs.value) void store.loadSongPage(1, PAGE_SIZE)
}

async function handleRandomFill(): Promise<void> {
  if (randomFilling.value || !store.queueRemaining) return
  randomFilling.value = true
  try {
    await store.randomFillQueue(Math.min(10, store.queueRemaining))
  } finally {
    randomFilling.value = false
  }
}

async function handleSearch(): Promise<void> {
  luckyMode.value = ''
  luckyIds.value = new Set()
  page.value = 1
  jumpPage.value = 1
  await store.searchCatalog()
  await scrollTop()
}

function clearSearch(): void {
  store.catalogQuery = ''
  luckyMode.value = ''
  luckyIds.value = new Set()
  page.value = 1
  jumpPage.value = 1
  void store.browseCatalog(true)
}

function openAlbumCard(album: SubsonicAlbum, event?: Event): void {
  const el = event?.currentTarget as HTMLElement | null
  const rect = el?.getBoundingClientRect()
  const width = Math.min(520, Math.max(320, window.innerWidth - 32))
  const left = rect
    ? Math.min(window.innerWidth - width - 16, Math.max(16, rect.right + 12))
    : Math.max(16, (window.innerWidth - width) / 2)
  const top = rect
    ? Math.min(window.innerHeight - 560, Math.max(16, rect.top - 24))
    : Math.max(16, (window.innerHeight - 560) / 2)
  dialogPos.value = { top: Math.max(16, top), left: Math.max(16, left) }
  void store.openAlbumPopover(album)
}

function closePopoverOnEscape(event: KeyboardEvent): void {
  if (event.key === 'Escape' && store.albumPopover) {
    event.stopPropagation()
    store.closeAlbumPopover()
  }
}

watch(
  () => [store.catalogSection, store.catalogMode, store.selectedArtist?.id, queryLower.value],
  () => {
    page.value = 1
    jumpPage.value = 1
  },
)

watch(pageCount, (count) => {
  if (page.value > count) {
    page.value = count
    jumpPage.value = count
  }
})

onMounted(() => document.addEventListener('keydown', closePopoverOnEscape))
onBeforeUnmount(() => document.removeEventListener('keydown', closePopoverOnEscape))
</script>

<template>
  <section class="work-panel faio-catalog-panel" aria-labelledby="catalog-title">
    <header class="catalog-panel__header">
      <div class="catalog-panel__title-block">
        <span class="catalog-panel__kicker">{{ t('requestMusicKicker') }}</span>
        <div class="catalog-panel__heading-row">
          <h2 id="catalog-title">{{ t('catalog') }}</h2>
          <small v-if="libraryAlbumTotal || librarySongTotal" class="catalog-panel__library-count" data-testid="catalog-library-count">
            {{ t('librarySummary', { albums: libraryAlbumTotal, songs: librarySongTotal }) }}
          </small>
        </div>
      </div>
      <div class="catalog-panel__header-actions">
        <button
          type="button"
          class="catalog-tonal-btn"
          :disabled="store.catalogLoading"
          :title="t('refresh')"
          @click="store.browseCatalog(true)"
        >
          <i aria-hidden="true" class="mdi mdi-refresh" /><span>{{ t('refresh') }}</span>
        </button>
        <button
          type="button"
          :class="['catalog-tonal-btn', { 'catalog-tonal-btn--active': luckyMode === store.catalogSection }]"
          :disabled="['playlists', 'favorites'].includes(store.catalogSection) || luckyLoading"
          :title="t('luckyTooltip')"
          data-testid="catalog-lucky-btn"
          @click="applyLucky"
        >
          <i aria-hidden="true" class="mdi mdi-shuffle-variant" /><span>{{ t('luckyPick') }}</span>
        </button>
        <button
          v-if="!store.soloOnlySession"
          type="button"
          class="catalog-tonal-btn"
          :title="t('makeWish')"
          @click="store.openInfo('wishes')"
        >
          <i aria-hidden="true" class="mdi mdi-star-shooting-outline" /><span>{{ t('makeWish') }}</span>
        </button>
        <button
          type="button"
          class="catalog-tonal-btn"
          :disabled="randomFilling || store.busy || !store.queueRemaining"
          :title="t('randomFill')"
          @click="handleRandomFill"
        >
          <i aria-hidden="true" class="mdi mdi-playlist-plus" /><span>{{ t('randomFill') }}</span>
        </button>
        <div v-if="!store.isSoloMode" class="catalog-panel__quota">{{ t('quota', { count: store.queueRemaining }) }}</div>
        <div v-else class="catalog-panel__quota catalog-panel__quota--solo">{{ t('modeSolo') }}</div>
      </div>
    </header>

    <nav class="catalog-panel__tabs" :aria-label="t('catalog')">
      <button
        v-for="tab in catalogTabs"
        :key="tab.value"
        type="button"
        :aria-current="store.catalogSection === tab.value ? 'page' : undefined"
        :class="{ 'catalog-panel__tab--active': store.catalogSection === tab.value }"
        :data-testid="`catalog-${tab.value}`"
        @click="selectTab(tab.value)"
      >
        <i aria-hidden="true" :class="`mdi ${tab.icon}`" />
        <span>{{ t(tab.value) }}</span>
        <i v-if="tab.value === 'favorites'" class="catalog-tab-badge">{{ favoritesCount }}</i>
        <i v-else-if="tab.value === 'playlists'" class="catalog-tab-badge">{{ store.filteredPlaylists.length }}</i>
      </button>
    </nav>

    <form v-if="store.catalogSection !== 'favorites'" class="catalog-panel__tools" role="search" @submit.prevent="handleSearch">
      <label class="catalog-search-field">
        <input
          v-model="store.catalogQuery"
          type="search"
          :placeholder="t('searchPlaceholder')"
          :aria-label="t('searchLibrary')"
        />
        <button v-if="store.catalogQuery" type="button" class="icon-button" :aria-label="t('clear')" @click="clearSearch">
          <i aria-hidden="true" class="mdi mdi-close" />
        </button>
        <button type="submit" class="icon-button" :aria-label="t('search')">
          <i aria-hidden="true" class="mdi mdi-magnify" />
        </button>
      </label>
      <select v-if="store.folders.length > 1" v-model="store.folderID" :aria-label="t('catalog')" @change="store.browseCatalog(true)">
        <option v-for="folder in store.folders" :key="folder.id" :value="folder.id">{{ folder.name }}</option>
      </select>
      <button v-if="luckyMode" type="button" class="catalog-tonal-btn catalog-tonal-btn--active" @click="clearLucky">
        <i aria-hidden="true" class="mdi mdi-close-circle-outline" /><span>{{ t('clearLucky') }}</span>
      </button>
    </form>

    <div v-if="store.catalogError" class="media-error" role="alert">{{ store.catalogError }}</div>

    <div ref="listRef" class="catalog-panel__list">
      <div v-if="store.catalogLoading || store.songPageLoading || luckyLoading" class="catalog-panel__loading" role="status">
        <span class="spinner large" />
      </div>

      <FavoritesPanel v-else-if="store.catalogSection === 'favorites'" embedded />

      <template v-else-if="store.catalogSection === 'playlists'">
        <div class="playlists-hub" data-testid="catalog-playlist-hub">
          <div class="smart-mix-section">
            <h4 class="hub-label">{{ t('smartMixes') }}</h4>
            <div class="smart-mix-grid">
              <article v-for="mix in smartMixes" :key="mix.kind" class="smart-mix-card">
                <button type="button" class="artist-open" @click="store.openSmartMix(mix.kind)">
                  <span class="playlist-icon"><i aria-hidden="true" :class="`mdi ${mix.icon}`" /></span>
                  <span><strong>{{ t(mix.label) }}</strong></span>
                </button>
                <button
                  type="button"
                  class="icon-button"
                  :disabled="!store.queueRemaining || store.busy"
                  :aria-label="t('queueAll')"
                  :title="t('queueAll')"
                  @click="store.queueSmartMix(mix.kind)"
                >
                  <i aria-hidden="true" class="mdi mdi-playlist-plus" />
                </button>
              </article>
            </div>
          </div>

          <h4 class="hub-label">{{ t('playlists') }}</h4>
          <div v-if="store.filteredPlaylists.length" class="playlist-grid" data-testid="catalog-playlist-grid">
            <article v-for="playlist in store.filteredPlaylists" :key="playlist.id" class="playlist-card-wrap">
              <button type="button" class="playlist-card-open" :aria-label="`${t('openPlaylist')} ${playlist.name}`" @click="store.openCatalogPlaylist(playlist)">
                <img v-if="(playlist.coverArt) && !store.isGuest" class="playlist-thumb" :src="store.coverURL(playlist.coverArt, 160)" alt="" loading="lazy" />
                <span v-else class="playlist-icon"><i aria-hidden="true" class="mdi mdi-playlist-music" /></span>
                <span class="playlist-card-meta">
                  <strong>{{ playlist.name }}</strong>
                  <small>
                    <span class="playlist-badge">{{ t(playlist.public ? 'publicPlaylist' : 'personalPlaylist') }}</span>
                    {{ playlist.owner ? ` · ${playlist.owner}` : '' }} · {{ t('tracksCount', { count: playlist.songCount || 0 }) }}
                  </small>
                </span>
              </button>
              <div class="catalog-card-actions">
                <button type="button" class="cover-queue" :disabled="!store.queueRemaining || store.busy" @click="store.addPlaylist(playlist)">
                  <i aria-hidden="true" class="mdi mdi-playlist-plus" />{{ t(store.isSoloMode ? 'queueAllSolo' : 'queueAll') }}
                </button>
                <button
                  v-if="store.isSoloMode"
                  type="button"
                  class="cover-queue cover-queue--together"
                  :disabled="store.busy"
                  @click="store.openSendToTogether({ kind: 'playlist', playlist })"
                >
                  <i aria-hidden="true" class="mdi mdi-send-check-outline" />{{ t('sendToTogether') }}
                </button>
              </div>
            </article>
          </div>
          <div v-else class="catalog-panel__empty">
            <i aria-hidden="true" class="mdi mdi-playlist-star" />
            <strong>{{ t('empty') }}</strong>
          </div>
        </div>
      </template>

      <template v-else-if="store.catalogSection === 'songs'">
        <div v-if="['playlist', 'mix'].includes(store.catalogMode)" class="catalog-artist-detail">
          <button type="button" class="icon-button" :aria-label="t('back')" :title="t('back')" @click="store.returnToCatalog">
            <i aria-hidden="true" class="mdi mdi-arrow-left" />
          </button>
          <div>
            <small>{{ store.catalogMode === 'playlist' ? 'PLAYLIST' : 'MIX' }}</small>
            <strong>{{ store.catalogTitle }}</strong>
          </div>
          <div class="toolbar" v-if="store.catalogPlaylist">
            <button
              type="button"
              class="catalog-tonal-btn"
              :disabled="!store.queueRemaining || store.busy"
              @click="store.addPlaylist(store.catalogPlaylist)"
            >
              <i aria-hidden="true" class="mdi mdi-playlist-plus" /><span>{{ t(store.isSoloMode ? 'queueAllSolo' : 'queueAll') }}</span>
            </button>
            <button
              v-if="store.isSoloMode"
              type="button"
              class="catalog-tonal-btn catalog-tonal-btn--active"
              :disabled="store.busy"
              @click="store.openSendToTogether({ kind: 'playlist', playlist: store.catalogPlaylist })"
            >
              <i aria-hidden="true" class="mdi mdi-send-check-outline" /><span>{{ t('sendToTogether') }}</span>
            </button>
          </div>
        </div>

        <div v-if="visibleSongs.length" data-testid="catalog-song-list">
          <div v-for="song in visibleSongs" :key="song.id" :class="['catalog-track', 'catalog-track--result', { 'catalog-track--solo': store.isSoloMode }]">
            <img v-if="(song.coverArt) && !store.isGuest" :src="store.coverURL(song.coverArt, 120)" alt="" loading="lazy" />
            <span v-else class="catalog-track__fallback"><i aria-hidden="true" class="mdi mdi-music-note" /></span>
            <div>
              <div class="catalog-track__title-row">
                <strong>{{ song.title }}</strong>
              </div>
              <small>
                <button type="button" class="catalog-metadata-link" @click="store.navigateArtist(song.artist || '', song.artistId)">
                  {{ song.artist || t('unknownArtist') }}
                </button>
                <template v-if="song.album">
                  ·
                  <button type="button" class="catalog-metadata-link" @click="store.navigateAlbum(song.album, song.albumId)">
                    {{ song.album }}
                  </button>
                </template>
              </small>
            </div>
            <time>{{ formatDuration(song.duration || 0) }}</time>
            <button
              type="button"
              class="icon-button"
              :aria-label="t(store.isStarred(song.id) ? 'unfavorite' : 'favorite')"
              :aria-pressed="store.isStarred(song.id)"
              @click="store.toggleStar(song)"
            >
              <i aria-hidden="true" :class="['mdi', store.isStarred(song.id) ? 'mdi-heart' : 'mdi-heart-outline']" />
            </button>
            <button
              v-if="store.isSoloMode"
              type="button"
              class="icon-button"
              :aria-label="t('playSolo')"
              :title="t('playSolo')"
              @click="store.playSoloNow(song)"
            >
              <i aria-hidden="true" class="mdi mdi-play-circle-outline" />
            </button>
            <button
              v-else-if="!store.soloOnlySession"
              type="button"
              class="icon-button"
              :aria-label="t('shareTrack')"
              :title="t('shareTrack')"
              @click="store.suggestTrackToChat(song)"
            >
              <i aria-hidden="true" class="mdi mdi-message-plus-outline" />
            </button>
            <button
              v-if="store.isSoloMode"
              type="button"
              class="icon-button catalog-send-together-btn"
              :disabled="store.busy"
              :aria-label="`${t('sendToTogether')} ${song.title}`"
              :title="t('sendToTogether')"
              @click="store.sendToTogether({ kind: 'track', song })"
            >
              <i aria-hidden="true" class="mdi mdi-send-check-outline" />
            </button>
            <button
              type="button"
              class="icon-button catalog-order-btn"
              :disabled="!store.queueRemaining || store.busy"
              :aria-label="`${t(store.isSoloMode ? 'queueSolo' : 'queueSong')} ${song.title}`"
              :title="t(store.isSoloMode ? 'queueSolo' : 'queueSong')"
              @click="store.addSong(song)"
            >
              <i aria-hidden="true" class="mdi mdi-plus" />
            </button>
          </div>
        </div>
        <div v-else class="catalog-panel__empty">
          <i aria-hidden="true" class="mdi mdi-music-note-off-outline" />
          <strong>{{ queryLower ? t('noMatches') : t('empty') }}</strong>
        </div>
      </template>

      <template v-else-if="store.catalogSection === 'artists' && !store.selectedArtist">
        <div v-if="visibleArtists.length" class="catalog-artist-grid" data-testid="catalog-artist-grid">
          <article v-for="artist in visibleArtists" :key="artist.id" class="catalog-artist-card">
            <button
              type="button"
              class="catalog-artist-card__open"
              :aria-label="`${t('openArtist')} ${artist.name}`"
              @click="store.openArtist(artist)"
            >
              <span class="catalog-artist-card__cover">
                <img v-if="artistCover(artist)" :src="artistCover(artist)" alt="" loading="lazy" />
                <span v-else class="catalog-cover-placeholder"><i aria-hidden="true" class="mdi mdi-account-music-outline" /></span>
              </span>
              <strong>{{ artist.name }}</strong>
              <small>{{ t('albumsCount', { count: artist.albumCount || 0 }) }}</small>
            </button>
            <button
              type="button"
              class="icon-button catalog-artist-card__favorite"
              :aria-label="t(store.isStarred(artist.id, 'artist') ? 'unfavorite' : 'favorite')"
              :aria-pressed="store.isStarred(artist.id, 'artist')"
              @click="store.toggleStar(artist, 'artist')"
            >
              <i aria-hidden="true" :class="['mdi', store.isStarred(artist.id, 'artist') ? 'mdi-heart' : 'mdi-heart-outline']" />
            </button>
          </article>
        </div>
        <div v-else class="catalog-panel__empty">
          <i aria-hidden="true" class="mdi mdi-account-music-outline" />
          <strong>{{ queryLower ? t('noMatches') : t('empty') }}</strong>
        </div>
      </template>

      <template v-else-if="store.catalogSection === 'albums' || (store.catalogSection === 'artists' && store.selectedArtist)">
        <div v-if="store.catalogSection === 'artists' && store.selectedArtist" class="catalog-artist-detail">
          <button type="button" class="icon-button" :aria-label="t('back')" :title="t('back')" @click="store.returnToCatalog">
            <i aria-hidden="true" class="mdi mdi-arrow-left" />
          </button>
          <div>
            <small>ARTIST</small>
            <strong>{{ store.selectedArtist.name }}</strong>
          </div>
          <span>{{ t('albumsCount', { count: store.artistAlbums.length }) }}</span>
        </div>
        <div v-else-if="store.catalogMode === 'mix'" class="catalog-artist-detail">
          <button type="button" class="icon-button" :aria-label="t('back')" :title="t('back')" @click="store.returnToCatalog">
            <i aria-hidden="true" class="mdi mdi-arrow-left" />
          </button>
          <div>
            <small>MIX</small>
            <strong>{{ store.catalogTitle }}</strong>
          </div>
          <span>{{ t('albumsCount', { count: filteredAlbums.length }) }}</span>
        </div>

        <div
          v-if="(store.catalogSection === 'artists' ? visibleArtistAlbums : visibleAlbums).length"
          class="catalog-album-grid"
          data-testid="catalog-album-grid"
        >
          <article
            v-for="album in (store.catalogSection === 'artists' ? visibleArtistAlbums : visibleAlbums)"
            :key="album.id"
            class="catalog-album-card"
            :data-album-id="album.id"
          >
            <div
              role="button"
              tabindex="0"
              class="catalog-album-card__open"
              :aria-label="`${t('openAlbum')} ${album.name}`"
              @click="openAlbumCard(album, $event)"
              @keydown.enter.prevent="openAlbumCard(album, $event)"
              @keydown.space.prevent="openAlbumCard(album, $event)"
            >
              <span class="catalog-album-card__cover">
                <img v-if="(album.coverArt) && !store.isGuest" :src="store.coverURL(album.coverArt, 320)" alt="" loading="lazy" />
                <span v-else class="catalog-cover-placeholder"><i aria-hidden="true" class="mdi mdi-album" /></span>
              </span>
              <strong>{{ album.name }}</strong>
              <button
                type="button"
                class="catalog-metadata-link catalog-album-card__artist"
                @click.stop="store.navigateArtist(album.artist || '', album.artistId)"
              >
                {{ album.artist || t('unknownArtist') }}
              </button>
              <small>
                {{ t('tracksCount', { count: album.songCount || 0 }) }}<template v-if="album.year"> · {{ album.year }}</template>
              </small>
            </div>
            <button
              type="button"
              class="icon-button catalog-album-card__favorite"
              :aria-label="t(store.isStarred(album.id, 'album') ? 'unfavorite' : 'favorite')"
              :aria-pressed="store.isStarred(album.id, 'album')"
              @click="store.toggleStar(album, 'album')"
            >
              <i aria-hidden="true" :class="['mdi', store.isStarred(album.id, 'album') ? 'mdi-heart' : 'mdi-heart-outline']" />
            </button>
          </article>
        </div>
        <div v-else class="catalog-panel__empty">
          <i aria-hidden="true" class="mdi mdi-album" />
          <strong>{{ queryLower ? t('noMatches') : t('empty') }}</strong>
        </div>
      </template>
    </div>

    <footer v-if="showPagination" class="catalog-panel__pagination" :aria-label="t('catalog')" data-testid="catalog-pagination">
      <div class="catalog-page-buttons">
        <button type="button" class="catalog-page-btn" :disabled="page <= 1" :aria-label="t('prevPage')" @click="goToPage(page - 1)">
          <i aria-hidden="true" class="mdi mdi-chevron-left" />
        </button>
        <template v-for="(token, idx) in paginationTokens" :key="`${token}-${idx}`">
          <span v-if="token === '…'" class="catalog-page-ellipsis">…</span>
          <button
            v-else
            type="button"
            :class="['catalog-page-btn', { active: token === page }]"
            :aria-current="token === page ? 'page' : undefined"
            @click="goToPage(token)"
          >
            {{ token }}
          </button>
        </template>
        <button type="button" class="catalog-page-btn" :disabled="page >= pageCount" :aria-label="t('nextPage')" @click="goToPage(page + 1)">
          <i aria-hidden="true" class="mdi mdi-chevron-right" />
        </button>
      </div>
      <label class="catalog-page-jump">
        <span>{{ t('jumpToPage') }}</span>
        <input
          v-model.number="jumpPage"
          type="number"
          inputmode="numeric"
          min="1"
          :max="pageCount"
          :aria-label="t('jumpToPage')"
          @keydown.enter.prevent="goToPage(jumpPage)"
        />
        <span>/ {{ pageCount }}</span>
      </label>
      <button type="button" class="icon-button catalog-page-go" :aria-label="t('goPage')" :title="t('goPage')" @click="goToPage(jumpPage)">
        <i aria-hidden="true" class="mdi mdi-arrow-right" />
      </button>
    </footer>

    <Teleport to="body">
      <div
        v-if="store.albumPopover"
        class="catalog-album-dialog-backdrop"
        role="presentation"
        @mousedown.self="store.closeAlbumPopover()"
      >
        <section
          aria-modal="true"
          role="dialog"
          class="catalog-album-dialog"
          :style="albumDialogStyle"
          :aria-label="`${t('openAlbum')} ${store.albumPopover.name}`"
          data-testid="catalog-album-dialog"
        >
          <header class="catalog-album-dialog__header">
            <button type="button" class="icon-button" :aria-label="t('close')" :title="t('close')" @click="store.closeAlbumPopover()">
              <i aria-hidden="true" class="mdi mdi-arrow-left" />
            </button>
            <div>
              <small>ALBUM</small>
              <strong>{{ store.albumPopover.name }}</strong>
              <button
                type="button"
                class="catalog-metadata-link"
                @click="store.closeAlbumPopover(); store.navigateArtist(store.albumPopover!.artist || '', store.albumPopover!.artistId)"
              >
                {{ store.albumPopover.artist || t('unknownArtist') }}
              </button>
            </div>
            <button
              type="button"
              class="icon-button"
              :aria-label="t(store.isStarred(store.albumPopover.id, 'album') ? 'unfavorite' : 'favorite')"
              :aria-pressed="store.isStarred(store.albumPopover.id, 'album')"
              @click="store.toggleStar(store.albumPopover, 'album')"
            >
              <i aria-hidden="true" :class="['mdi', store.isStarred(store.albumPopover.id, 'album') ? 'mdi-heart' : 'mdi-heart-outline']" />
            </button>
          </header>

          <div class="catalog-album-dialog__hero">
            <img v-if="(store.albumPopover.coverArt) && !store.isGuest" :src="store.coverURL(store.albumPopover.coverArt, 320)" :alt="store.albumPopover.name" />
            <span v-else class="catalog-cover-placeholder"><i aria-hidden="true" class="mdi mdi-album" /></span>
            <div>
              <span>
                {{ t('tracksCount', { count: store.albumPopover.song?.length || store.albumPopover.songCount || 0 }) }}
                <template v-if="popoverDuration"> · {{ formatDuration(popoverDuration) }}</template>
              </span>
              <div>
                <button
                  type="button"
                  class="catalog-tonal-btn"
                  :disabled="!store.queueRemaining || store.busy"
                  data-testid="queue-whole-album"
                  @click="store.addAlbum(store.albumPopover)"
                >
                  <i aria-hidden="true" class="mdi mdi-playlist-plus" /><span>{{ t(store.isSoloMode ? 'queueAllSolo' : 'queueAll') }}</span>
                </button>
                <button
                  v-if="store.isSoloMode"
                  type="button"
                  class="catalog-tonal-btn catalog-tonal-btn--active"
                  :disabled="store.busy"
                  data-testid="send-album-to-together"
                  @click="store.openSendToTogether({ kind: 'album', album: store.albumPopover })"
                >
                  <i aria-hidden="true" class="mdi mdi-send-check-outline" /><span>{{ t('sendAlbumToTogether') }}</span>
                </button>
                <button v-if="!store.soloOnlySession" type="button" class="catalog-text-btn" @click="store.suggestAlbumToChat(store.albumPopover)">
                  <i aria-hidden="true" class="mdi mdi-message-plus-outline" /><span>{{ t('shareTrack') }}</span>
                </button>
              </div>
            </div>
          </div>

          <div class="catalog-album-dialog__tracks">
            <div v-if="store.albumPopoverLoading" class="catalog-panel__loading"><span class="spinner" /></div>
            <div
              v-for="(track, index) in (store.albumPopover.song || [])"
              v-else
              :key="track.id"
              :class="['catalog-track', 'catalog-album-dialog__track', { 'catalog-track--solo': store.isSoloMode }]"
            >
              <span>{{ track.track || index + 1 }}</span>
              <div>
                <div class="catalog-track__title-row">
                  <strong>{{ track.title }}</strong>
                </div>
              </div>
              <time>{{ formatDuration(track.duration || 0) }}</time>
              <button
                type="button"
                class="icon-button"
                :aria-label="t(store.isStarred(track.id) ? 'unfavorite' : 'favorite')"
                :aria-pressed="store.isStarred(track.id)"
                @click="store.toggleStar(track)"
              >
                <i aria-hidden="true" :class="['mdi', store.isStarred(track.id) ? 'mdi-heart' : 'mdi-heart-outline']" />
              </button>
              <button
                v-if="store.isSoloMode"
                type="button"
                class="icon-button"
                :aria-label="t('playSolo')"
                :title="t('playSolo')"
                @click="store.playSoloNow(track)"
              >
                <i aria-hidden="true" class="mdi mdi-play-circle-outline" />
              </button>
              <button
                v-else-if="!store.soloOnlySession"
                type="button"
                class="icon-button"
                :aria-label="t('shareTrack')"
                :title="t('shareTrack')"
                @click="store.closeAlbumPopover(); store.suggestTrackToChat(track)"
              >
                <i aria-hidden="true" class="mdi mdi-message-plus-outline" />
              </button>
              <button
                v-if="store.isSoloMode"
                type="button"
                class="icon-button catalog-send-together-btn"
                :disabled="store.busy"
                :aria-label="`${t('sendToTogether')} ${track.title}`"
                :title="t('sendToTogether')"
                @click="store.sendToTogether({ kind: 'track', song: track })"
              >
                <i aria-hidden="true" class="mdi mdi-send-check-outline" />
              </button>
              <button
                type="button"
                class="icon-button catalog-order-btn"
                :disabled="!store.queueRemaining || store.busy"
                :aria-label="`${t(store.isSoloMode ? 'queueSolo' : 'queueSong')} ${track.title}`"
                :title="t(store.isSoloMode ? 'queueSolo' : 'queueSong')"
                @click="store.addSong(track)"
              >
                <i aria-hidden="true" class="mdi mdi-plus" />
              </button>
            </div>
          </div>
        </section>
      </div>
    </Teleport>
  </section>
</template>
