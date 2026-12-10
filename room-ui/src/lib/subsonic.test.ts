import { afterEach, describe, expect, it, vi } from 'vitest'

import { SubsonicClient } from './subsonic'

describe('SubsonicClient catalog browsing', () => {
  afterEach(() => vi.restoreAllMocks())

  it('loads songs, newest albums and artists from Navidrome in one catalog refresh', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = new URL(String(input))
      let payload: Record<string, unknown> = {}
      if (url.pathname.endsWith('/getRandomSongs.view')) {
        payload = { randomSongs: { song: [{ id: 'song-1', title: 'Song One' }] } }
      } else if (url.pathname.endsWith('/getAlbumList2.view')) {
        payload = { albumList2: { album: [{ id: 'album-1', name: 'Album One' }] } }
      } else if (url.pathname.endsWith('/getArtists.view')) {
        payload = { artists: { index: [{ name: 'A', artist: [{ id: 'artist-1', name: 'Artist One' }] }] } }
      }
      return {
        ok: true,
        status: 200,
        json: async () => ({ 'subsonic-response': { status: 'ok', ...payload } }),
      } as Response
    })

    const client = new SubsonicClient('https://music.example.test', {
      username: 'listener', salt: 'salt', token: 'token',
    })
    const catalog = await client.browse(7)

    expect(catalog.songs.map((song) => song.id)).toEqual(['song-1'])
    expect(catalog.albums.map((album) => album.id)).toEqual(['album-1'])
    expect(catalog.artists.map((artist) => artist.id)).toEqual(['artist-1'])

    const calledURLs = fetchMock.mock.calls.map(([input]) => new URL(String(input)))
    const songsURL = calledURLs.find((url) => url.pathname.endsWith('/getRandomSongs.view'))
    const albumsURL = calledURLs.find((url) => url.pathname.endsWith('/getAlbumList2.view'))
    expect(songsURL?.searchParams.get('musicFolderId')).toBe('7')
    expect(songsURL?.searchParams.get('size')).toBe('80')
    expect(albumsURL?.searchParams.get('musicFolderId')).toBe('7')
    expect(albumsURL?.searchParams.get('type')).toBe('newest')
  })
})

describe('new Subsonic helpers', () => {
  afterEach(() => vi.restoreAllMocks())
  it('requests bounded random songs from the selected library', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue({ ok: true, json: async () => ({ 'subsonic-response': { status: 'ok', randomSongs: { song: [{ id: 'r', title: 'Random' }] } } }) } as Response)
    const client = new SubsonicClient('https://music.test', { username: 'u', salt: 's', token: 't' })
    expect((await client.randomSongs(9))[0].id).toBe('r')
    let url = new URL(String(fetchMock.mock.calls[0][0]))
    expect(url.searchParams.get('size')).toBe('20')
    expect(url.searchParams.get('musicFolderId')).toBe('9')
    await client.randomSongs(7, 5)
    url = new URL(String(fetchMock.mock.calls[1][0]))
    expect(url.searchParams.get('size')).toBe('5')
  })
  it('provides typed song, album and artist search results and handles absent lists', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue({ ok: true, json: async () => ({ 'subsonic-response': { status: 'ok', searchResult3: { song: [{ id: 's' }], album: [{ id: 'a' }], artist: [{ id: 'r' }] } } }) } as Response)
    const client = new SubsonicClient('https://music.test', { username: 'u', salt: 's', token: 't' })
    expect(await client.searchSongs('Night', 7)).toEqual([{ id: 's' }])
    expect(await client.searchAlbums('Night', 7)).toEqual([{ id: 'a' }])
    expect(await client.searchArtists('Night', 7)).toEqual([{ id: 'r' }])
    for (const [input] of fetchMock.mock.calls) {
      const url = new URL(String(input)); expect(url.searchParams.get('query')).toBe('Night'); expect(url.searchParams.get('musicFolderId')).toBe('7')
    }
    fetchMock.mockResolvedValue({ ok: true, json: async () => ({ 'subsonic-response': { status: 'ok' } }) } as Response)
    expect(await client.searchSongs('Missing', 7)).toEqual([])
  })

  it('paginates full album catalog beyond 500 and fetches arbitrary song pages via search3', async () => {
    const first500 = Array.from({ length: 500 }, (_, i) => ({ id: `a-${i}`, name: `Album ${i}` }))
    const tail12 = Array.from({ length: 12 }, (_, i) => ({ id: `a-${500 + i}`, name: `Album ${500 + i}` }))
    vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
      const url = new URL(String(input))
      if (url.pathname.endsWith('/getAlbumList2.view')) {
        const offset = Number(url.searchParams.get('offset') || 0)
        return { ok: true, json: async () => ({ 'subsonic-response': { status: 'ok', albumList2: { album: offset === 0 ? first500 : tail12 } } }) } as Response
      }
      if (url.pathname.endsWith('/search3.view')) {
        const offset = Number(url.searchParams.get('songOffset') || 0)
        return { ok: true, json: async () => ({ 'subsonic-response': { status: 'ok', searchResult3: { song: [{ id: `song-${offset}`, title: `Track ${offset}` }] } } }) } as Response
      }
      if (url.pathname.endsWith('/getScanStatus.view')) {
        return { ok: true, json: async () => ({ 'subsonic-response': { status: 'ok', scanStatus: { count: 28705 } } }) } as Response
      }
      return { ok: true, json: async () => ({ 'subsonic-response': { status: 'ok' } }) } as Response
    })
    const client = new SubsonicClient('https://music.test', { username: 'u', salt: 's', token: 't' })
    const albums = await client.allAlbums(1)
    expect(albums).toHaveLength(512)
    expect(await client.scanCount()).toBe(28705)
    const pageSongs = await client.songPage(1, 240, 24)
    expect(pageSongs[0].id).toBe('song-240')
  })
})
