import { SubsonicClient, SubsonicError } from './subsonic'
import { errorText } from './i18n'
import type { GatewayClient } from './gateway'
import type { CatalogResults, LyricLine, SubsonicPlaylist } from '../types'

// A guest has no Navidrome account. Metadata comes through the gateway, which
// asks Navidrome as the guest account; audio comes from the guest's share of
// the room queue, one stream URL per track the room holds.
export class GuestSubsonicClient extends SubsonicClient {
  private streams: Record<string, string> = {}

  constructor(
    private readonly gateway: GatewayClient,
    private readonly roomID: string,
  ) {
    super('', { username: '', salt: '', token: '' })
  }

  protected override async request(method: string, parameters: Record<string, string | number | undefined> = {}): Promise<Record<string, any>> {
    const query = new URLSearchParams()
    for (const [key, value] of Object.entries(parameters)) {
      if (value !== undefined && value !== '') query.set(key, String(value))
    }
    const body = await this.gateway.guestSubsonic(this.roomID, method, query).catch(() => {
      throw new SubsonicError(errorText('subsonic_failed'))
    })
    const envelope = body['subsonic-response'] || {}
    if (envelope.status !== 'ok') throw new SubsonicError(errorText('subsonic_failed'))
    return envelope
  }

  setStreams(streams: Record<string, string>): void {
    this.streams = { ...streams }
  }

  hasStream(songID: string): boolean {
    return Boolean(this.streams[songID])
  }

  override assertSameOrigin(): void {}

  override streamURL(songID: string): string {
    return this.streams[songID] || ''
  }

  override coverURL(): string {
    return ''
  }

  override async scanCount(): Promise<number> {
    return 0
  }

  override async lyrics(): Promise<LyricLine[]> {
    return []
  }

  override async starred(): Promise<CatalogResults> {
    return { songs: [], albums: [], artists: [] }
  }

  override async playlists(): Promise<SubsonicPlaylist[]> {
    return []
  }

  override async setStarred(): Promise<void> {
    throw new SubsonicError(errorText('guest_forbidden'), 'guest_forbidden')
  }
}
