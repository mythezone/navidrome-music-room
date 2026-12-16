import { errorText, t } from './i18n'
import type {
  CatalogResults,
  LyricLine,
  NavidromeProof,
  SubsonicAlbum,
  SubsonicArtist,
  SubsonicPlaylist,
  SubsonicSong,
  TrackRef,
} from '../types'
import { parseLRC } from './sync'

interface SubsonicEnvelope {
  'subsonic-response'?: Record<string, any>
}

export class SubsonicError extends Error {
  constructor(message: string, public readonly code = 'subsonic_failed') {
    super(message)
  }
}

function list<T>(value: T[] | undefined | null): T[] {
  return Array.isArray(value) ? value : []
}

export class SubsonicClient {
  constructor(
    private readonly baseURL: string,
    private readonly proof: NavidromeProof,
  ) {}

  protected url(method: string, parameters: Record<string, string | number | undefined> = {}): URL {
    const endpoint = new URL(`${this.baseURL.replace(/\/$/, '')}/rest/${method}.view`)
    const query = new URLSearchParams({
      u: this.proof.username,
      s: this.proof.salt,
      t: this.proof.token,
      v: '1.16.1',
      c: 'NavidromeMusicRoomWeb',
      f: 'json',
    })
    for (const [key, value] of Object.entries(parameters)) {
      if (value !== undefined && value !== '') query.set(key, String(value))
    }
    endpoint.search = query.toString()
    return endpoint
  }

  protected async request(method: string, parameters: Record<string, string | number | undefined> = {}): Promise<Record<string, any>> {
    const response = await fetch(this.url(method, parameters), {
      headers: { Accept: 'application/json' },
      credentials: 'same-origin',
    })
    const body = (await response.json().catch(() => ({}))) as SubsonicEnvelope
    const envelope = body['subsonic-response'] || {}
    if (!response.ok || envelope.status !== 'ok') {
      throw new SubsonicError(errorText('subsonic_failed'))
    }
    return envelope
  }

  assertSameOrigin(origin = window.location.origin): void {
    if (new URL(this.baseURL, origin).origin !== origin) {
      throw new SubsonicError(errorText('same_origin_required'), 'same_origin_required')
    }
  }

  async folders(): Promise<Array<{ id: number; name: string }>> {
    const result = await this.request('getMusicFolders')
    return list<Record<string, unknown>>(result.musicFolders?.musicFolder).map((folder) => ({
      id: Number(folder.id),
      name: String(folder.name || String(folder.id)),
    }))
  }

  async browse(folderID: number): Promise<CatalogResults> {
    const [songsResponse, albumsResponse, artistsResponse] = await Promise.all([
      this.request('getRandomSongs', { size: 80, musicFolderId: folderID }),
      this.request('getAlbumList2', { type: 'newest', size: 500, offset: 0, musicFolderId: folderID }),
      this.request('getArtists', { musicFolderId: folderID }),
    ])
    const artists: SubsonicArtist[] = []
    for (const group of list<Record<string, any>>(artistsResponse.artists?.index)) {
      artists.push(...list<SubsonicArtist>(group.artist))
    }
    return {
      songs: list<SubsonicSong>(songsResponse.randomSongs?.song),
      albums: list<SubsonicAlbum>(albumsResponse.albumList2?.album),
      artists,
    }
  }

  async scanCount(): Promise<number> {
    try {
      const result = await this.request('getScanStatus')
      return Math.max(0, Number(result.scanStatus?.count || 0))
    } catch {
      return 0
    }
  }

  async allAlbums(
    folderID: number,
    type: 'newest' | 'alphabeticalByName' | 'recent' | 'frequent' = 'newest',
    onBatch?: (accumulated: SubsonicAlbum[]) => void,
  ): Promise<SubsonicAlbum[]> {
    const chunkSize = 500
    const all: SubsonicAlbum[] = []
    const seen = new Set<string>()
    let offset = 0
    while (offset < 50_000) {
      const result = await this.request('getAlbumList2', {
        type,
        size: chunkSize,
        offset,
        musicFolderId: folderID,
      })
      const batch = list<SubsonicAlbum>(result.albumList2?.album)
      for (const album of batch) {
        if (!seen.has(album.id)) {
          seen.add(album.id)
          all.push(album)
        }
      }
      if (onBatch) onBatch([...all])
      if (batch.length < chunkSize) break
      offset += chunkSize
    }
    return all
  }

  async songPage(folderID: number, offset: number, size = 24, query = ''): Promise<SubsonicSong[]> {
    const result = await this.request('search3', {
      query,
      songCount: size,
      songOffset: Math.max(0, offset),
      albumCount: 0,
      artistCount: 0,
      musicFolderId: folderID,
    })
    return list<SubsonicSong>(result.searchResult3?.song)
  }

  async search(query: string, folderID: number): Promise<CatalogResults> {
    const result = await this.request('search3', {
      query,
      songCount: 500,
      albumCount: 200,
      artistCount: 100,
      musicFolderId: folderID,
    })
    const search = result.searchResult3 || {}
    return {
      songs: list<SubsonicSong>(search.song),
      albums: list<SubsonicAlbum>(search.album),
      artists: list<SubsonicArtist>(search.artist),
    }
  }

  async randomSongs(folderID: number, size = 20): Promise<SubsonicSong[]> {
    const result = await this.request('getRandomSongs', { musicFolderId: folderID, size })
    return list<SubsonicSong>(result.randomSongs?.song)
  }

  async searchSongs(query: string, folderID: number): Promise<SubsonicSong[]> {
    return (await this.search(query, folderID)).songs
  }

  async searchAlbums(query: string, folderID: number): Promise<SubsonicAlbum[]> {
    return (await this.search(query, folderID)).albums
  }

  async searchArtists(query: string, folderID: number): Promise<SubsonicArtist[]> {
    return (await this.search(query, folderID)).artists
  }

  async song(id: string): Promise<SubsonicSong> {
    return (await this.request('getSong', { id })).song as SubsonicSong
  }

  async album(albumID: string): Promise<SubsonicAlbum> {
    const result = await this.request('getAlbum', { id: albumID })
    return result.album as SubsonicAlbum
  }

  async artistAlbums(artistID: string): Promise<SubsonicAlbum[]> {
    const result = await this.request('getArtist', { id: artistID })
    return list<SubsonicAlbum>(result.artist?.album)
  }

  async albumList(
    type: 'newest' | 'recent' | 'frequent' | 'random',
    folderID: number,
    size = 24,
  ): Promise<SubsonicAlbum[]> {
    const result = await this.request('getAlbumList2', { type, size, musicFolderId: folderID })
    return list<SubsonicAlbum>(result.albumList2?.album)
  }

  async starred(): Promise<CatalogResults> {
    const result = await this.request('getStarred2')
    const starred = result.starred2 || {}
    return {
      songs: list<SubsonicSong>(starred.song),
      albums: list<SubsonicAlbum>(starred.album),
      artists: list<SubsonicArtist>(starred.artist),
    }
  }

  async playlists(): Promise<SubsonicPlaylist[]> {
    const result = await this.request('getPlaylists')
    return list<SubsonicPlaylist>(result.playlists?.playlist)
  }

  async playlist(playlistID: string): Promise<SubsonicPlaylist> {
    const result = await this.request('getPlaylist', { id: playlistID })
    return result.playlist as SubsonicPlaylist
  }

  async setStarred(kind: 'song' | 'album' | 'artist', id: string, starred: boolean): Promise<void> {
    const key = kind === 'song' ? 'id' : kind === 'album' ? 'albumId' : 'artistId'
    await this.request(starred ? 'star' : 'unstar', { [key]: id })
  }

  streamURL(songID: string): string {
    return this.url('stream', { id: songID, format: 'raw' }).toString()
  }

  coverURL(coverID: string | undefined, size = 720): string {
    return coverID ? this.url('getCoverArt', { id: coverID, size }).toString() : ''
  }

  async lyrics(song: SubsonicSong): Promise<LyricLine[]> {
    try {
      const result = await this.request('getLyricsBySongId', { id: song.id })
      const entries = list<Record<string, any>>(result.lyricsList?.structuredLyrics)
      const preferred = entries.find((entry) => entry.synced) || entries[0]
      const lines = list<Record<string, unknown>>(preferred?.line).map((line) => ({
        time: Math.max(0, Number(line.start || 0) / 1000),
        text: String(line.value || '').trim(),
      })).filter((line) => line.text)
      if (lines.length) return lines
    } catch {
      // Older servers can omit getLyricsBySongId; fall through to legacy lyrics.
    }
    try {
      const result = await this.request('getLyrics', { artist: song.artist, title: song.title })
      return parseLRC(String(result.lyrics?.value || result.lyrics || ''))
    } catch {
      return []
    }
  }

  toTrack(song: SubsonicSong, musicFolderID: number): TrackRef {
    return {
      id: song.id,
      musicFolderID: song.musicFolderId || musicFolderID,
      albumID: song.albumId,
      artistID: song.artistId,
      title: song.title || t('unknownSong'),
      artist: song.artist || t('unknownArtist'),
      album: song.album || t('unknownAlbum'),
      durationSeconds: Number(song.duration || 0),
      coverArtID: song.coverArt,
    }
  }
}
