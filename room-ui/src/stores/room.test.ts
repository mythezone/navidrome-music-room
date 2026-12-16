import { createPinia, disposePinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { GatewayClient, GatewayError } from '../lib/gateway'
import { SubsonicClient } from '../lib/subsonic'
import { eqPresets } from '../lib/eq'
import { setLocale } from '../lib/i18n'
import { chatMessage, gatewaySession, roomSnapshot } from '../test/fixtures'
import { useRoomStore } from './room'

let pinia: ReturnType<typeof createPinia>
beforeEach(() => {
  localStorage.clear()
  setLocale('en')
  vi.useFakeTimers()
  vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => {})
  vi.spyOn(HTMLMediaElement.prototype, 'load').mockImplementation(() => {})
  vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue()
  pinia = createPinia(); setActivePinia(pinia)
})
afterEach(() => { disposePinia(pinia); vi.useRealTimers(); vi.restoreAllMocks(); vi.unstubAllGlobals(); document.querySelectorAll('audio').forEach(audio => audio.remove()) })
function room() {
  const store = useRoomStore()
  store.configure({ roomID: '0123456789abcdef0123456789abcdef', gatewayPrefix: '/music-room', invitation: '' })
  store.session = gatewaySession()
  store.snapshot = roomSnapshot()
  return store
}
describe('room playback permissions', () => {
  it('permits room-wide skipping and own requests only when disabled room-wide', () => {
    const store = room()
    expect(store.canSkip).toBe(false)
    store.snapshot = { ...store.snapshot!, room: { ...store.room!, allowMemberSkip: true } }
    expect(store.canSkip).toBe(true)
    store.snapshot = { ...store.snapshot!, room: { ...store.room!, allowMemberSkip: false }, playback: { ...store.playback!, contributorUsername: 'LISTENER' } }
    expect(store.canSkip).toBe(true)
    store.snapshot = { ...store.snapshot!, playback: { ...store.playback!, currentTrack: undefined } }
    expect(store.canSkip).toBe(false)
  })
  it('allows managers and honors explicit server permissions including false', () => {
    const store = room()
    store.session = { ...store.session!, user: { ...store.session!.user, adminRole: true } }
    expect(store.canManage).toBe(true)
    expect(store.canSkip).toBe(true)
    store.snapshot = { ...store.snapshot!, permissions: { canManage: false, canControl: false, canSkip: false, canReorderQueue: false, canFulfillWish: false } }
    expect(store.permissions).toEqual({ canManage: false, canControl: false, canSkip: false, canReorderQueue: false, canFulfillWish: false })
    store.snapshot = { ...store.snapshot!, permissions: { ...store.snapshot!.permissions!, canSkip: true } }
    expect(store.canSkip).toBe(true)
  })
  it('gates next separately from manager control and uses the latest revision', async () => {
    const store = room()
    const playback = vi.spyOn(GatewayClient.prototype, 'playback').mockResolvedValue({ ...store.playback!, revision: 3 })
    await store.next(); expect(playback).not.toHaveBeenCalled()
    await store.previous(); expect(playback).not.toHaveBeenCalled()
    store.snapshot = { ...store.snapshot!, room: { ...store.room!, allowMemberSkip: true } }
    await store.next()
    expect(playback).toHaveBeenCalledWith(store.roomID, 'next', 2, undefined)
    expect(store.playback?.revision).toBe(3)
  })
  it('refreshes on revision conflicts instead of retrying a stale command', async () => {
    const store = room(); store.snapshot = { ...store.snapshot!, self: { ...store.self!, role: 'owner' } }
    const fresh = roomSnapshot(); fresh.playback.revision = 9
    vi.spyOn(GatewayClient.prototype, 'playback').mockRejectedValue(new GatewayError('conflict', 409, 'revision_conflict'))
    const snapshot = vi.spyOn(GatewayClient.prototype, 'snapshot').mockResolvedValue(fresh)
    await store.next()
    expect(snapshot).toHaveBeenCalledOnce()
    expect(store.playback?.revision).toBe(9)
  })
  it('enables the OS next-track handler for a member with skip permission', async () => {
    const setActionHandler = vi.fn()
    vi.stubGlobal('MediaMetadata', class { constructor(public metadata: unknown) {} })
    vi.stubGlobal('navigator', { mediaSession: { setActionHandler }, userAgent: 'Test', maxTouchPoints: 0 })
    const store = room()
    store.snapshot = { ...store.snapshot!, room: { ...store.room!, allowMemberSkip: true } }
    await nextTick()
    expect(setActionHandler).toHaveBeenCalledWith('nexttrack', expect.any(Function))
    store.snapshot = { ...store.snapshot!, room: { ...store.room!, allowMemberSkip: false } }
    await nextTick()
    expect(setActionHandler).toHaveBeenLastCalledWith('seekto', null)
    expect(setActionHandler).toHaveBeenCalledWith('nexttrack', null)
  })
})
describe('chat state', () => {
  it('counts unseen incoming messages once, excluding self, visible chat and updates', async () => {
    const store = room()
    vi.spyOn(GatewayClient.prototype, 'memberProfile').mockRejectedValue(new Error('no profile'))
    vi.spyOn(GatewayClient.prototype, 'achievements').mockRejectedValue(new Error('no profile'))
    function event(type: 'chat_message' | 'chat_updated', message = chatMessage()) { store.handleEvent({ type, roomID: store.roomID, serverTime: '', payload: message }) }
    event('chat_message'); event('chat_message'); expect(store.unreadChatCount).toBe(1)
    event('chat_message', chatMessage({ messageID: 'own', senderUsername: 'LISTENER' })); expect(store.unreadChatCount).toBe(1)
    event('chat_updated', chatMessage({ messageID: 'unloaded', recalledAt: new Date().toISOString(), body: '' })); expect(store.messages).toHaveLength(2)
    event('chat_updated', chatMessage({ recalledAt: new Date().toISOString(), body: '' })); expect(store.unreadChatCount).toBe(1)
    store.chatVisible = true; expect(store.unreadChatCount).toBe(0)
    event('chat_message', chatMessage({ messageID: 'visible' })); expect(store.unreadChatCount).toBe(0)
    expect(store.messages).toHaveLength(3)
    await nextTick()
  })
  it('preserves draft references after a failed send and deduplicates suggestions', async () => {
    const store = room()
    store.suggestTrackToChat({ id: 'song', title: 'Song' }); store.suggestTrackToChat({ id: 'song', title: 'Song' })
    expect(store.draftReferences).toHaveLength(1)
    vi.spyOn(GatewayClient.prototype, 'sendMessage').mockRejectedValue(new GatewayError('rate', 429, 'chat_rate_limited'))
    expect(await store.sendChat({ body: '', references: store.draftReferences })).toBe(false)
    expect(store.draftReferences).toHaveLength(1)
  })
})
describe('Web Audio EQ', () => {
  it('keeps preset gains, clamps custom values and persists preferences', async () => {
    const store = room()
    for (const preset of Object.keys(eqPresets) as Array<keyof typeof eqPresets>) {
      await store.applyEqPreset(preset)
      expect(store.eqBands.map(band => band.gain)).toEqual(eqPresets[preset])
      expect(store.eqPreset).toBe(preset)
    }
    store.setEqBandGain(0, 100)
    expect(store.eqBands[0].gain).toBe(12)
    expect(store.eqPreset).toBe('custom')
    expect(JSON.parse(localStorage.getItem('nmr:eq:v1')!).gains[0]).toBe(12)
    store.setEqBandGain(0, NaN); expect(store.eqBands[0].gain).toBe(12)
  })
  it('connects exactly five filters once and applies/bypasses their gains', async () => {
    const filters: Array<{ type: string; frequency: { value: number }; Q: { value: number }; gain: { setTargetAtTime: ReturnType<typeof vi.fn> }; connect: ReturnType<typeof vi.fn>; disconnect: ReturnType<typeof vi.fn> }> = []
    const source = { connect: vi.fn(), disconnect: vi.fn() }
    const output = { gain: { value: 1 }, connect: vi.fn(), disconnect: vi.fn() }
    const createSource = vi.fn(() => source)
    vi.stubGlobal('AudioContext', class {
      state = 'running'; currentTime = 0; destination = {}
      createMediaElementSource = createSource
      createGain = () => output
      createBiquadFilter() {
        const filter = { type: '', frequency: { value: 0 }, Q: { value: 0 }, gain: { setTargetAtTime: vi.fn() }, connect: vi.fn(), disconnect: vi.fn() }
        filters.push(filter); return filter
      }
      resume = vi.fn().mockResolvedValue(undefined)
      close = vi.fn().mockResolvedValue(undefined)
    })
    const store = room()
    await store.applyEqPreset('bass')
    expect(filters.map(filter => filter.frequency.value)).toEqual([60, 230, 910, 3600, 14000])
    expect(filters.map(filter => filter.type)).toEqual(['lowshelf', 'peaking', 'peaking', 'peaking', 'highshelf'])
    filters.forEach((filter, index) => expect(filter.gain.setTargetAtTime).toHaveBeenLastCalledWith(eqPresets.bass[index], 0, .025))
    await store.setEqEnabled(false)
    filters.forEach(filter => expect(filter.gain.setTargetAtTime).toHaveBeenLastCalledWith(0, 0, .025))
    await store.setEqEnabled(true)
    expect(store.loudnessEnabled).toBe(true)
    store.setLoudness(false)
    store.setVolume(0.25)
    expect(output.gain.value).toBe(0.25)
    expect(localStorage.getItem('nmr:loudness')).toBe('false')
    store.setLoudness(true)
    expect(output.gain.value).toBe(0.25)
    expect(createSource).toHaveBeenCalledOnce()
  })
  it('bypasses a saved EQ on mobile to preserve native background audio', async () => {
    localStorage.setItem('nmr:eq:v1', JSON.stringify({ enabled: true, preset: 'bass', gains: [6, 3, 0, -1, -2] }))
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (iPhone)')
    const store = room()
    expect(store.nativeBackgroundPlayback).toBe(true)
    expect(store.loudnessEnabled).toBe(false)
    expect(store.eqEnabled).toBe(false)
    await store.setEqEnabled(true)
    expect(store.eqEnabled).toBe(false)
  })
})

describe('local audio synchronization', () => {
  it('retains the media element when locally paused and seeks on manual synchronization', async () => {
    const store = room()
    const state = roomSnapshot(); state.playback.status = 'playing'; state.playback.serverTime = new Date().toISOString()
    store.handleEvent({ type: 'snapshot', payload: state, roomID: store.roomID, serverTime: '' })
    await store.startListening()
    const audio = document.querySelector('audio')!
    expect(audio).toBeTruthy()
    store.stopListening()
    expect(document.querySelector('audio')).toBe(audio)
    await store.startListening()
    expect(store.isListening).toBe(true)
    const fresh = roomSnapshot(); fresh.playback.positionSeconds = 80
    vi.spyOn(GatewayClient.prototype, 'snapshot').mockResolvedValue(fresh)
    await store.synchronizePlayback()
    expect(audio.currentTime).toBe(80)
    expect(store.currentTime).toBe(80)
  })

  it('does not seek on visibilitychange or snapshot reconnect when playing within tolerance', async () => {
    vi.setSystemTime(new Date('2026-11-30T10:00:00.000Z'))
    vi.stubGlobal('WebSocket', class extends EventTarget {
      static OPEN = 1
      readyState = 1
      close() { this.readyState = 3 }
    })
    localStorage.setItem('username', 'listener')
    localStorage.setItem('subsonic-salt', 'abcdef')
    localStorage.setItem('subsonic-token', '0123456789abcdef0123456789abcdef')
    const initial = roomSnapshot()
    initial.playback.status = 'playing'
    initial.playback.positionSeconds = 10
    initial.playback.serverTime = '2026-11-30T10:00:00.000Z'
    initial.playback.anchorServerTime = '2026-11-30T10:00:00.000Z'
    vi.spyOn(GatewayClient.prototype, 'exchange').mockResolvedValue(gatewaySession())
    vi.spyOn(GatewayClient.prototype, 'join').mockResolvedValue({ room: initial.room })
    const snapshotSpy = vi.spyOn(GatewayClient.prototype, 'snapshot').mockResolvedValue(initial)
    vi.spyOn(GatewayClient.prototype, 'websocketTicket').mockResolvedValue({ webSocketURL: 'ws://localhost/socket', expiresAt: '' })
    vi.spyOn(SubsonicClient.prototype, 'folders').mockResolvedValue([{ id: 7, name: 'Library' }])
    vi.spyOn(SubsonicClient.prototype, 'browse').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'starred').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'playlists').mockResolvedValue([])
    vi.spyOn(SubsonicClient.prototype, 'lyrics').mockResolvedValue([])

    const store = room()
    await store.start()
    await store.startListening()
    const audio = document.querySelector('audio')!
    Object.defineProperty(audio, 'paused', { configurable: true, get: () => false })
    expect(audio.currentTime).toBe(10)

    // Simulate 15 seconds elapsed while tab was hidden and audio kept playing locally
    // with 1.2s of harmless drift (within 2.25s tolerance) and 3s of server clock skew.
    vi.setSystemTime(new Date('2026-11-30T10:00:15.000Z'))
    audio.currentTime = 23.8
    const currentTimeSetter = vi.spyOn(audio, 'currentTime', 'set')
    const returned = roomSnapshot()
    returned.playback.status = 'playing'
    returned.playback.revision = initial.playback.revision
    returned.playback.positionSeconds = 25
    returned.playback.serverTime = '2026-11-30T10:00:12.000Z'
    returned.playback.anchorServerTime = '2026-11-30T10:00:12.000Z'
    snapshotSpy.mockResolvedValueOnce(returned)

    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))
    await Promise.resolve()
    await Promise.resolve()

    expect(snapshotSpy).toHaveBeenCalledTimes(2)
    expect(currentTimeSetter).not.toHaveBeenCalled()
    expect(audio.currentTime).toBe(23.8)

    // Reconnect snapshot with the same revision and tolerance also must not force-seek.
    store.handleEvent({ type: 'snapshot', payload: returned, roomID: store.roomID, serverTime: returned.playback.serverTime })
    expect(currentTimeSetter).not.toHaveBeenCalled()

    // Once real drift exceeds 2.25s, returning to the tab does resync.
    audio.currentTime = 20
    snapshotSpy.mockResolvedValueOnce(returned)
    document.dispatchEvent(new Event('visibilitychange'))
    await Promise.resolve()
    await Promise.resolve()
    expect(currentTimeSetter).toHaveBeenCalledWith(25)
    expect(audio.currentTime).toBe(25)
  })
})

describe('realtime reconnection', () => {
  it('ignores late events from a socket that has been replaced', async () => {
    const sockets: Array<EventTarget & { readyState: number }> = []
    vi.stubGlobal('WebSocket', class extends EventTarget {
      static OPEN = 1
      readyState = 1
      constructor() { super(); sockets.push(this) }
      close() { this.readyState = 3 }
    })
    localStorage.setItem('username', 'listener')
    localStorage.setItem('subsonic-salt', 'abcdef')
    localStorage.setItem('subsonic-token', '0123456789abcdef0123456789abcdef')
    vi.spyOn(GatewayClient.prototype, 'exchange').mockResolvedValue(gatewaySession())
    vi.spyOn(GatewayClient.prototype, 'join').mockResolvedValue({ room: roomSnapshot().room })
    vi.spyOn(GatewayClient.prototype, 'snapshot').mockResolvedValue(roomSnapshot())
    vi.spyOn(GatewayClient.prototype, 'websocketTicket').mockResolvedValue({ webSocketURL: 'ws://localhost/socket', expiresAt: '' })
    vi.spyOn(SubsonicClient.prototype, 'folders').mockResolvedValue([{ id: 7, name: 'Library' }])
    vi.spyOn(SubsonicClient.prototype, 'browse').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'starred').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'playlists').mockResolvedValue([])
    vi.spyOn(SubsonicClient.prototype, 'lyrics').mockResolvedValue([])
    const store = room()
    await store.start()
    sockets[0].dispatchEvent(new Event('open'))
    expect(store.connected).toBe(true)
    sockets[0].readyState = 3
    sockets[0].dispatchEvent(new Event('close'))
    await vi.advanceTimersByTimeAsync(750)
    expect(sockets).toHaveLength(2)
    sockets[1].dispatchEvent(new Event('open'))
    sockets[0].dispatchEvent(new Event('close'))
    sockets[0].dispatchEvent(new MessageEvent('message', { data: JSON.stringify({ type: 'chat_message', payload: chatMessage() }) }))
    expect(store.connected).toBe(true)
    expect(store.messages).toEqual([])
  })
})

describe('P1 lobby, playlists and lyrics timing offset', () => {
  it('auto-joins when lobby finds one open room and shows picker for multiple rooms', async () => {
    localStorage.setItem('username', 'listener')
    localStorage.setItem('subsonic-salt', 'abcdef')
    localStorage.setItem('subsonic-token', '0123456789abcdef0123456789abcdef')
    vi.spyOn(GatewayClient.prototype, 'exchange').mockResolvedValue(gatewaySession())
    const singleRoom = roomSnapshot().room
    vi.spyOn(GatewayClient.prototype, 'rooms').mockResolvedValueOnce({ rooms: [singleRoom] })
    const joinSpy = vi.spyOn(GatewayClient.prototype, 'join').mockResolvedValue({ room: singleRoom })
    vi.spyOn(GatewayClient.prototype, 'snapshot').mockResolvedValue(roomSnapshot())
    vi.spyOn(GatewayClient.prototype, 'websocketTicket').mockResolvedValue({ webSocketURL: 'ws://localhost/socket', expiresAt: '' })
    vi.spyOn(SubsonicClient.prototype, 'folders').mockResolvedValue([{ id: 7, name: 'Library' }])
    vi.spyOn(SubsonicClient.prototype, 'browse').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'starred').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'playlists').mockResolvedValue([])
    vi.spyOn(SubsonicClient.prototype, 'lyrics').mockResolvedValue([])

    const store = useRoomStore()
    store.configure({ gatewayPrefix: '/music-room', roomID: '', invitation: '', lobby: true })
    await store.start()
    expect(joinSpy).toHaveBeenCalledWith(singleRoom.roomID)
    expect(store.phase).toBe('ready')

    // With two open rooms, stays in lobby picker phase
    const secondRoom = { ...singleRoom, roomID: 'fedcba9876543210fedcba9876543210', name: 'Room B' }
    vi.spyOn(GatewayClient.prototype, 'rooms').mockResolvedValueOnce({ rooms: [singleRoom, secondRoom] })
    const store2 = useRoomStore()
    store2.configure({ gatewayPrefix: '/music-room', roomID: '', invitation: '', lobby: true })
    await store2.start()
    expect(store2.phase).toBe('lobby')
    expect(store2.availableRooms).toHaveLength(2)
  })

  it('adjusts and persists per-track lyrics timing offset cleanly', () => {
    const store = useRoomStore()
    store.snapshot = roomSnapshot()
    store.lyrics = [
      { time: 1.0, text: 'Line 1' },
      { time: 5.0, text: 'Line 2' },
      { time: 10.0, text: 'Line 3' },
    ]
    store.currentTime = 4.6
    expect(store.activeLyricIndex).toBe(0)

    store.adjustLyricOffset(0.5)
    expect(store.lyricOffset).toBe(0.5)
    expect(store.activeLyricIndex).toBe(1)

    store.resetLyricOffset()
    expect(store.lyricOffset).toBe(0)
    expect(store.activeLyricIndex).toBe(0)
  })
})

describe('solo listening mode, send-to-together & member listening presence', () => {
  it('isolates room WebSocket playback events during solo mode and resyncs when returning to together', async () => {
    vi.setSystemTime(new Date('2026-12-10T10:00:00.000Z'))
    localStorage.setItem('username', 'listener')
    localStorage.setItem('subsonic-salt', 'abcdef')
    localStorage.setItem('subsonic-token', '0123456789abcdef0123456789abcdef')
    vi.spyOn(GatewayClient.prototype, 'exchange').mockResolvedValue(gatewaySession())
    vi.spyOn(GatewayClient.prototype, 'join').mockResolvedValue({ room: roomSnapshot().room })
    vi.spyOn(GatewayClient.prototype, 'snapshot').mockResolvedValue(roomSnapshot())
    vi.spyOn(GatewayClient.prototype, 'websocketTicket').mockResolvedValue({ webSocketURL: 'ws://localhost/socket', expiresAt: '' })
    vi.spyOn(GatewayClient.prototype, 'updatePresence').mockResolvedValue({
      roomID: roomSnapshot().room.roomID,
      username: 'listener',
      displayName: 'Listener',
      role: 'member',
      active: true,
      online: true,
      listeningMode: 'solo',
      joinedAt: '2026-11-18T12:00:00Z',
      lastSeenAt: '2026-12-10T10:00:00Z',
    })
    vi.spyOn(SubsonicClient.prototype, 'folders').mockResolvedValue([{ id: 7, name: 'Library' }])
    vi.spyOn(SubsonicClient.prototype, 'browse').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'starred').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'playlists').mockResolvedValue([])
    vi.spyOn(SubsonicClient.prototype, 'lyrics').mockResolvedValue([])

    const store = room()
    await store.start()
    await store.setListeningMode('solo')
    expect(store.isSoloMode).toBe(true)

    store.playSoloNow({ id: 'solo-1', title: 'My Solo Track', artist: 'Solo Artist', album: 'Solo Album', duration: 200, musicFolderId: 7 })
    expect(store.currentTrack?.id).toBe('solo-1')
    const audio = document.querySelector('audio')!
    expect(audio.src).toContain('id=solo-1')

    // Incoming room playback update must NOT hijack Solo playback.
    const nextRoomState = roomSnapshot().playback
    nextRoomState.revision = 9
    nextRoomState.status = 'playing'
    nextRoomState.currentTrack = { id: 'room-next', musicFolderID: 7, title: 'Room Track', artist: 'DJ', album: 'Mix', durationSeconds: 180 }
    vi.spyOn(GatewayClient.prototype, 'snapshot').mockResolvedValue({ ...roomSnapshot(), playback: nextRoomState })
    store.handleEvent({ type: 'playback', roomID: store.roomID, serverTime: '', payload: nextRoomState })
    expect(store.roomPlayback?.currentTrack?.id).toBe('room-next')
    expect(store.currentTrack?.id).toBe('solo-1')
    expect(audio.src).toContain('id=solo-1')

    // Switching back to together restores room playback audio.
    await store.setListeningMode('together')
    expect(store.isSoloMode).toBe(false)
    expect(store.currentTrack?.id).toBe('room-next')
    expect(audio.src).toContain('id=room-next')
  })

  it('supports starting solo from lobby and sending current track + chat card to a together room', async () => {
    localStorage.setItem('username', 'listener')
    localStorage.setItem('subsonic-salt', 'abcdef')
    localStorage.setItem('subsonic-token', '0123456789abcdef0123456789abcdef')
    const singleRoom = roomSnapshot().room
    vi.spyOn(GatewayClient.prototype, 'exchange').mockResolvedValue(gatewaySession())
    vi.spyOn(GatewayClient.prototype, 'rooms').mockResolvedValue({ rooms: [singleRoom] })
    const joinSpy = vi.spyOn(GatewayClient.prototype, 'join').mockResolvedValue({ room: singleRoom })
    const addTrackSpy = vi.spyOn(GatewayClient.prototype, 'addTrack').mockResolvedValue({
      entry: {
        queueID: 'q-1',
        position: 0,
        track: { id: 'solo-2', musicFolderID: 7, title: 'Push Track', artist: 'Push Artist', album: 'Push Album', durationSeconds: 190 },
        contributorUsername: 'listener',
        contributorDisplayName: 'Listener',
        createdAt: new Date().toISOString(),
      },
      queue: [],
    })
    const chatSpy = vi.spyOn(GatewayClient.prototype, 'sendMessage').mockResolvedValue(chatMessage({ messageID: 'msg-push' }))
    vi.spyOn(SubsonicClient.prototype, 'folders').mockResolvedValue([{ id: 7, name: 'Library' }])
    vi.spyOn(SubsonicClient.prototype, 'browse').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'starred').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'playlists').mockResolvedValue([])
    vi.spyOn(SubsonicClient.prototype, 'lyrics').mockResolvedValue([])

    const store = useRoomStore()
    store.configure({ gatewayPrefix: '/music-room', roomID: '', invitation: '', lobby: true })
    await store.startSoloFromLobby()
    expect(store.phase).toBe('ready')
    expect(store.soloOnlySession).toBe(true)
    expect(store.isSoloMode).toBe(true)

    const ok = await store.sendToTogether(
      { kind: 'track', song: { id: 'solo-2', title: 'Push Track', artist: 'Push Artist', album: 'Push Album', duration: 190, musicFolderId: 7 } },
      { comment: 'Recommend this!', alsoChat: true },
    )
    expect(ok).toBe(true)
    expect(joinSpy).toHaveBeenCalledWith(singleRoom.roomID)
    expect(addTrackSpy).toHaveBeenCalledWith(singleRoom.roomID, expect.objectContaining({ id: 'solo-2', title: 'Push Track' }))
    expect(chatSpy).toHaveBeenCalledWith(singleRoom.roomID, expect.objectContaining({ body: 'Recommend this!' }))
  })

  it('cycles solo tracks on ended honoring repeat mode and updates member solo presence from events', async () => {
    localStorage.setItem('username', 'listener')
    localStorage.setItem('subsonic-salt', 'abcdef')
    localStorage.setItem('subsonic-token', '0123456789abcdef0123456789abcdef')
    vi.spyOn(GatewayClient.prototype, 'exchange').mockResolvedValue(gatewaySession())
    vi.spyOn(GatewayClient.prototype, 'join').mockResolvedValue({ room: roomSnapshot().room })
    vi.spyOn(GatewayClient.prototype, 'snapshot').mockResolvedValue(roomSnapshot())
    vi.spyOn(GatewayClient.prototype, 'websocketTicket').mockResolvedValue({ webSocketURL: 'ws://localhost/socket', expiresAt: '' })
    vi.spyOn(GatewayClient.prototype, 'updatePresence').mockResolvedValue({
      roomID: roomSnapshot().room.roomID,
      username: 'listener',
      displayName: 'Listener',
      role: 'member',
      active: true,
      online: true,
      joinedAt: '2026-11-18T12:00:00Z',
      lastSeenAt: '2026-12-10T10:00:00Z',
    })
    vi.spyOn(SubsonicClient.prototype, 'folders').mockResolvedValue([{ id: 7, name: 'Library' }])
    vi.spyOn(SubsonicClient.prototype, 'browse').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'starred').mockResolvedValue({ songs: [], albums: [], artists: [] })
    vi.spyOn(SubsonicClient.prototype, 'playlists').mockResolvedValue([])
    vi.spyOn(SubsonicClient.prototype, 'lyrics').mockResolvedValue([])

    const store = room()
    await store.start()
    store.snapshot = {
      ...store.snapshot!,
      members: [
        { username: 'alice', displayName: 'Alice', role: 'member', active: true, online: true, joinedAt: '', lastSeenAt: '' },
      ],
    }

    store.handleEvent({
      type: 'presence',
      roomID: store.roomID,
      serverTime: '',
      payload: {
        onlineUsernames: ['alice'],
        onlineCount: 1,
        listening: {
          alice: {
            mode: 'solo',
            status: 'playing',
            soloTrack: { id: 'alice-track', musicFolderID: 7, albumID: 'alb-a', artistID: 'art-a', title: 'Alice Song', artist: 'Alice Artist', album: 'Alice Album', durationSeconds: 210 },
          },
        },
      },
    })
    expect(store.members[0].listeningMode).toBe('solo')
    expect(store.members[0].soloTrack?.title).toBe('Alice Song')

    // Solo ended repeat test
    await store.setListeningMode('solo')
    store.playSoloNow({ id: 't1', title: 'Track 1', duration: 100, musicFolderId: 7 })
    await store.addSong({ id: 't2', title: 'Track 2', duration: 120, musicFolderId: 7 })
    const audio = document.querySelector('audio')!
    store.soloRepeatMode = 'one'
    audio.dispatchEvent(new Event('ended'))
    expect(store.currentTrack?.id).toBe('t1')

    store.soloRepeatMode = 'all'
    audio.dispatchEvent(new Event('ended'))
    expect(store.currentTrack?.id).toBe('t2')
    expect(store.queue.some(entry => entry.track.id === 't1')).toBe(true)

    // Act on member's solo track while in Solo mode plays it locally
    await store.actOnMemberTrack(store.members[0].soloTrack!, 'solo')
    expect(store.currentTrack?.id).toBe('alice-track')
  })
})

describe('guests', () => {
  it('joins through a guest link and plays the room from share stream URLs', async () => {
    vi.stubGlobal('WebSocket', class extends EventTarget { static OPEN = 1; readyState = 1; close() { this.readyState = 3 } })
    const guest = { guestID: 'g1', roomID: '0123456789abcdef0123456789abcdef', inviteID: 'i1', username: 'guest:g1', displayName: 'Sunny', invitedBy: 'listener', invitedByName: 'Listener', createdAt: '' }
    const redeem = vi.spyOn(GatewayClient.prototype, 'redeemGuest')
      .mockRejectedValueOnce(new GatewayError('taken', 409, 'guest_name_taken'))
      .mockImplementation(async function (this: GatewayClient) {
        const session = { ...gatewaySession(), user: { username: 'guest:g1', displayName: 'Sunny', adminRole: false, musicFolderIDs: [7] }, guest, room: roomSnapshot().room }
        this.setSession(session)
        return session
      })
    const media = vi.spyOn(GatewayClient.prototype, 'guestMedia').mockResolvedValue({ tracks: {} })
    vi.spyOn(GatewayClient.prototype, 'snapshot').mockResolvedValue({ ...roomSnapshot(), self: { ...roomSnapshot().self, username: 'guest:g1', role: 'guest' } })
    vi.spyOn(GatewayClient.prototype, 'websocketTicket').mockResolvedValue({ webSocketURL: 'ws://localhost/socket', expiresAt: '' })
    const metadata = vi.spyOn(GatewayClient.prototype, 'guestSubsonic').mockResolvedValue({ 'subsonic-response': { status: 'ok', musicFolders: { musicFolder: [{ id: 7, name: 'Library' }] }, randomSongs: {}, albumList2: {}, artists: {}, searchResult3: {} } })

    const store = useRoomStore()
    store.configure({ roomID: '0123456789abcdef0123456789abcdef', gatewayPrefix: '/music-room', invitation: '', guestLink: 'guest-token' })
    localStorage.setItem('nmr:guest-name:v1', 'Sunny')
    await store.start()
    // The link joins at once under the remembered name, falling back to a
    // generated one when someone else holds it.
    expect(redeem).toHaveBeenNthCalledWith(1, '0123456789abcdef0123456789abcdef', 'guest-token', 'Sunny')
    expect(redeem).toHaveBeenNthCalledWith(2, '0123456789abcdef0123456789abcdef', 'guest-token', '')
    expect(store.phase).toBe('ready')
    expect(store.isGuest).toBe(true)
    expect(store.guestCard).toBe('welcome')

    vi.spyOn(GatewayClient.prototype, 'renameGuest').mockResolvedValue({ ...guest, displayName: 'Robin' })
    expect(await store.renameGuest(' Robin ')).toBe(true)
    expect(store.session?.user.displayName).toBe('Robin')
    expect(localStorage.getItem('nmr:guest-name:v1')).toBe('Robin')
    store.closeGuestCard()
    expect(store.guestCard).toBe('')
    expect(localStorage.getItem('nmr:guest-welcomed:v1')).toBe('1')
    expect(metadata).toHaveBeenCalledWith('0123456789abcdef0123456789abcdef', 'getMusicFolders', expect.any(URLSearchParams))
    expect(store.coverURL('cover-1')).toBe('')
    const audio = document.querySelector('audio')!
    expect(audio.getAttribute('src')).toBeNull()

    media.mockResolvedValue({ tracks: { 'song-1': 'https://music.example/share/s/token-1' } })
    store.handleEvent({ type: 'guest_media', roomID: store.roomID, serverTime: new Date().toISOString(), payload: {} })
    await vi.waitFor(() => expect(audio.src).toBe('https://music.example/share/s/token-1'))

    await store.setListeningMode('solo')
    expect(store.isSoloMode).toBe(false)
  })

  it('lets a logged-in member through a guest link as themselves, and gives them their own', async () => {
    vi.stubGlobal('WebSocket', class extends EventTarget { static OPEN = 1; readyState = 1; close() { this.readyState = 3 } })
    localStorage.setItem('username', 'listener')
    localStorage.setItem('subsonic-salt', 'abcdef')
    localStorage.setItem('subsonic-token', '0123456789abcdef0123456789abcdef')
    window.history.replaceState(null, '', '/music-room/join/0123456789abcdef0123456789abcdef/#guest=inviter-token')
    const initial = roomSnapshot()
    initial.room.guestsEnabled = true
    vi.spyOn(GatewayClient.prototype, 'exchange').mockResolvedValue(gatewaySession())
    vi.spyOn(GatewayClient.prototype, 'join').mockResolvedValue({ room: initial.room })
    vi.spyOn(GatewayClient.prototype, 'snapshot').mockResolvedValue(initial)
    vi.spyOn(GatewayClient.prototype, 'websocketTicket').mockResolvedValue({ webSocketURL: 'ws://localhost/socket', expiresAt: '' })
    const link = vi.spyOn(GatewayClient.prototype, 'guestLink').mockResolvedValue({ guestLink: 'member-token', shareURL: 'https://music.example/music-room/join/guest/member-token' })
    const redeem = vi.spyOn(GatewayClient.prototype, 'redeemGuest')
    vi.spyOn(SubsonicClient.prototype, 'folders').mockResolvedValue([{ id: 7, name: 'Library' }])
    vi.spyOn(SubsonicClient.prototype, 'browse').mockResolvedValue({ songs: [], albums: [], artists: [] })

    const store = useRoomStore()
    store.configure({ roomID: '0123456789abcdef0123456789abcdef', gatewayPrefix: '/music-room', invitation: '', guestLink: 'inviter-token' })
    await store.start()
    expect(store.phase).toBe('ready')
    expect(store.isGuest).toBe(false)
    expect(redeem).not.toHaveBeenCalled()
    // The guest link is only offered in the share dialog, never put in the address bar.
    expect(link).not.toHaveBeenCalled()
    await store.loadGuestLink()
    expect(link).toHaveBeenCalledWith('0123456789abcdef0123456789abcdef')
    expect(store.myGuestShareURL).toBe('https://music.example/music-room/join/guest/member-token')
    expect(window.location.hash).toBe('#guest=inviter-token')
  })

  it('ends the visit when the gateway refuses the guest, and redeems again after a stale reload', async () => {
    vi.stubGlobal('WebSocket', class extends EventTarget { static OPEN = 1; readyState = 1; close() { this.readyState = 3 } })
    const guest = { guestID: 'g1', roomID: '0123456789abcdef0123456789abcdef', inviteID: 'i1', username: 'guest:g1', displayName: 'Sunny', invitedBy: 'listener', invitedByName: 'Listener', createdAt: '' }
    sessionStorage.setItem('nmr:guest-session:0123456789abcdef0123456789abcdef', JSON.stringify({ ...gatewaySession(), guest }))
    const media = vi.spyOn(GatewayClient.prototype, 'guestMedia').mockRejectedValueOnce(new GatewayError('ended', 401, 'session_expired')).mockResolvedValue({ tracks: {} })
    const redeem = vi.spyOn(GatewayClient.prototype, 'redeemGuest').mockImplementation(async function (this: GatewayClient) {
      const session = { ...gatewaySession(), guest, room: roomSnapshot().room }
      this.setSession(session)
      return session
    })
    vi.spyOn(GatewayClient.prototype, 'snapshot').mockResolvedValue(roomSnapshot())
    vi.spyOn(GatewayClient.prototype, 'websocketTicket').mockResolvedValue({ webSocketURL: 'ws://localhost/socket', expiresAt: '' })
    vi.spyOn(GatewayClient.prototype, 'guestSubsonic').mockResolvedValue({ 'subsonic-response': { status: 'ok', musicFolders: { musicFolder: [{ id: 7, name: 'Library' }] } } })
    localStorage.setItem('nmr:guest-welcomed:v1', '1')
    const store = useRoomStore()
    store.configure({ roomID: '0123456789abcdef0123456789abcdef', gatewayPrefix: '/music-room', invitation: '', guestLink: 'guest-token' })
    await store.start()
    // The stale session is dropped and the link redeemed again; no welcome card a second time.
    expect(redeem).toHaveBeenCalledTimes(1)
    expect(store.phase).toBe('ready')
    expect(store.guestCard).toBe('')

    media.mockRejectedValue(new GatewayError('ended', 403, 'guest_ended'))
    store.handleEvent({ type: 'guest_media', roomID: store.roomID, serverTime: new Date().toISOString(), payload: {} })
    await vi.waitFor(() => expect(store.phase).toBe('error'))
    expect(store.errorCode).toBe('guest_ended')
  })
})
