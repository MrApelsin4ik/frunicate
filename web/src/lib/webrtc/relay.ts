import { SCREEN_SHARE } from '../conference/screen'
import type { MeshCallHandlers } from './mesh'
import type { VideoRole } from './signaling'

type Role = 'audio' | VideoRole
interface MediaFeed { participant: string; role: Role; session: string }
interface MediaStatus { feeds: MediaFeed[]; videoSuppressed: boolean }
interface PeerSession {
  peer: RTCPeerConnection
  request: AbortController
  location?: string
}
interface Publication extends PeerSession { track: MediaStreamTrack; sender: RTCRtpSender }
interface Subscription extends PeerSession { feed: MediaFeed }

export async function negotiateRelay(peer: RTCPeerConnection, path: string, signal: AbortSignal,
  onSession: (location: string) => void, whip?: { path: string; token: string }) {
  const offer = await peer.createOffer()
  await peer.setLocalDescription(offer)
  await waitForIce(peer, signal)
  const headers = new Headers({ 'Content-Type': 'application/sdp' })
  if (whip) headers.set('Authorization', 'Bearer ' + whip.token)
  const response = await fetch(path, { method: 'POST', headers, body: peer.localDescription?.sdp, signal, redirect: 'error' })
  if (!response.ok) {
    if (whip) {
      const { error } = await response.json().catch(() => ({}))
      throw new Error(typeof error === 'string' ? error : 'Не удалось подключить трансляцию')
    }
    throw new Error(`Media negotiation failed (${response.status})`)
  }
  const location = response.headers.get('Location')
  if (whip) {
    if (!location?.startsWith(whip.path + '/') || !/^[a-f0-9]{32}$/.test(location.slice(whip.path.length + 1))) {
      throw new Error('Сервер не вернул адрес трансляции')
    }
    onSession(location)
  } else if (location?.startsWith('/api/conferences/')) onSession(location)
  await peer.setRemoteDescription({ type: 'answer', sdp: await response.text() })
}

function waitForIce(peer: RTCPeerConnection, signal: AbortSignal): Promise<void> {
  if (peer.iceGatheringState === 'complete') return Promise.resolve()
  return new Promise((resolve, reject) => {
    const done = () => {
      clearTimeout(timer)
      peer.removeEventListener('icegatheringstatechange', changed)
      signal.removeEventListener('abort', done)
      if (signal.aborted) reject(signal.reason)
      else resolve()
    }
    const changed = () => { if (peer.iceGatheringState === 'complete') done() }
    const timer = setTimeout(done, 2200)
    peer.addEventListener('icegatheringstatechange', changed)
    signal.addEventListener('abort', done, { once: true })
    if (signal.aborted) done()
  })
}

export function releaseRelay(location: string, token?: string) {
  const headers = token ? { Authorization: 'Bearer ' + token } : undefined
  void fetch(location, { method: 'DELETE', headers, keepalive: true, redirect: 'error' }).catch(() => {})
}

export class ConferenceRelay {
  private wanted = new Map<Role, MediaStreamTrack>()
  private outgoing = new Map<Role, Publication>()
  private incoming = new Map<string, Subscription>()
  private participants = new Set<string>()
  private stopped = false
  private allowVideo = true
  private monitorOwnScreen = false
  private suppressed = false
  private timer: ReturnType<typeof setTimeout> | undefined
  private status = new AbortController()
  private path: string

  constructor(room: string, private self: string, private iceServers: RTCIceServer[],
    private handlers: MeshCallHandlers, private screenOnly = false) {
    this.path = `/api/conferences/${encodeURIComponent(room)}/media/${self}`
    void this.poll()
  }

  add(id: string) {
    this.participants.add(id)
    if (this.screenOnly) return
    // Media begins when the participant enables a source.
    this.handlers.onConnectionStateChange?.(id, 'connected')
    this.handlers.onCandidateTypeChange?.(id, 'relay')
  }

  remove(id: string) {
    this.participants.delete(id)
    for (const [key, subscription] of this.incoming) {
      if (subscription.feed.participant === id) this.removeIncoming(key)
    }
  }

  setTrack(role: Role, track?: MediaStreamTrack) {
    if (track) this.wanted.set(role, track)
    else this.wanted.delete(role)
    this.updatePublications()
  }

  setVideoReception(enabled: boolean) {
    this.allowVideo = enabled
    if (!enabled) {
      for (const [key, subscription] of this.incoming) {
        if (subscription.feed.role !== 'audio' && subscription.feed.participant !== this.self) this.removeIncoming(key)
      }
    }
  }

  setOwnScreenMonitoring(enabled: boolean) {
    this.monitorOwnScreen = enabled
    if (!enabled) this.removeIncoming(this.self + '/screen')
  }

  private updatePublications() {
    if (this.stopped) return
    for (const [role, pub] of this.outgoing) {
      const wanted = this.wanted.get(role)
      if (!wanted || (role !== 'audio' && this.suppressed)) {
        this.removePublication(role, pub)
      } else if (pub.track !== wanted) {
        pub.track = wanted
        void pub.sender.replaceTrack(wanted).catch(() => this.removePublication(role, pub))
      }
    }
    for (const [role, track] of this.wanted) {
      if (!this.outgoing.has(role) && (role === 'audio' || !this.suppressed)) {
        void this.publish(role, track)
      }
    }
  }

  private async poll() {
    let interval = this.screenOnly ? 2300 : 1000
    try {
      if (this.screenOnly && !this.participants.size && !this.monitorOwnScreen) return
      const res = await fetch(this.path, { signal: this.status.signal, cache: 'no-store' })
      if (!res.ok) return
      const { feeds, videoSuppressed } = await res.json() as MediaStatus
      if (this.stopped) return
      if (this.suppressed !== videoSuppressed) {
        this.suppressed = videoSuppressed
        this.handlers.onVideoSuppressed?.(videoSuppressed)
      }
      this.updatePublications()
      if (feeds.length) interval = 1000
      const wanted = new Map(feeds
        .filter(feed => (!this.screenOnly || feed.role === 'screen') &&
          (feed.participant === this.self ? this.monitorOwnScreen && feed.role === 'screen' :
            this.participants.has(feed.participant) && (this.allowVideo || feed.role === 'audio')))
        .map(feed => [feed.participant + '/' + feed.role, feed]))
      for (const [key, subscription] of this.incoming) {
        if (wanted.get(key)?.session !== subscription.feed.session) this.removeIncoming(key)
      }
      for (const [key, feed] of wanted) {
        if (!this.incoming.has(key)) void this.subscribe(key, feed)
      }
    } catch {
      // Requests retry while the signaling connection stays open.
    } finally {
      if (!this.stopped) this.timer = setTimeout(() => void this.poll(), interval)
    }
  }

  private async publish(role: Role, track: MediaStreamTrack) {
    const peer = new RTCPeerConnection({ iceServers: this.iceServers })
    const sender = peer.addTransceiver(track, {
      direction: 'sendonly',
      sendEncodings: role === 'screen' ? [{ maxBitrate: SCREEN_SHARE.bitrate, maxFramerate: SCREEN_SHARE.fps }] : undefined,
    }).sender
    const pub = { peer, sender, track, request: new AbortController() } as Publication
    this.outgoing.set(role, pub)
    const failed = () => this.removePublication(role, pub)
    peer.onconnectionstatechange = () => { if (peer.connectionState === 'failed' || peer.connectionState === 'closed') failed() }
    try {
      await negotiateRelay(peer, this.path + '/' + role, pub.request.signal, (location) => {
        if (pub.request.signal.aborted) releaseRelay(location)
        else pub.location = location
      })
    } catch {
      failed()
    }
  }

  private removePublication(role: Role, publication: Publication) {
    if (this.outgoing.get(role) !== publication) return
    this.outgoing.delete(role)
    this.closePeer(publication)
  }

  private async subscribe(key: string, feed: MediaFeed) {
    const peer = new RTCPeerConnection({ iceServers: this.iceServers })
    peer.addTransceiver(feed.role === 'audio' ? 'audio' : 'video', { direction: 'recvonly' })
    const subscription: Subscription = { peer, request: new AbortController(), feed }
    this.incoming.set(key, subscription)
    peer.ontrack = ({ track }) => {
      if (this.incoming.get(key) === subscription) this.renderTrack(feed, track)
    }
    const failed = () => { if (this.incoming.get(key) === subscription) this.removeIncoming(key) }
    peer.onconnectionstatechange = () => { if (peer.connectionState === 'failed' || peer.connectionState === 'closed') failed() }
    try {
      await negotiateRelay(peer, `${this.path}/watch/${feed.participant}/${feed.role}/${feed.session}`, subscription.request.signal,
        (location) => {
          if (subscription.request.signal.aborted) releaseRelay(location)
          else subscription.location = location
        })
    } catch {
      failed()
    }
  }

  private renderTrack(feed: MediaFeed, track?: MediaStreamTrack) {
    if (feed.participant === this.self) this.handlers.onLocalScreenTrack?.(track)
    else if (feed.role === 'audio') this.handlers.onParticipantAudioTrack?.(feed.participant, track)
    else this.handlers.onParticipantVideoTrack?.(feed.participant, feed.role, track)
  }

  private removeIncoming(key: string) {
    const subscription = this.incoming.get(key)
    if (!subscription) return
    this.incoming.delete(key)
    this.closePeer(subscription)
    this.renderTrack(subscription.feed)
  }

  private closePeer(session: PeerSession) {
    session.request.abort()
    session.peer.close()
    if (session.location) releaseRelay(session.location)
  }

  close() {
    this.stopped = true
    clearTimeout(this.timer)
    this.status.abort()
    for (const [role, publication] of this.outgoing) this.removePublication(role, publication)
    for (const key of this.incoming.keys()) this.removeIncoming(key)
  }
}
