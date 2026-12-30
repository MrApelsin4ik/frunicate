import { limitScreenSender } from '../conference/screen'
// Mesh WebRTC call engine: one RTCPeerConnection per remote participant,
// wired up with the "perfect negotiation" pattern so offer/answer glare
// between simultaneous joins resolves deterministically without a manual
// signaling state machine per pair.
//
// Video is role-based (camera / screen can be sent simultaneously, each as
// its own RTCRtpSender) rather than "the one video track" -- see VideoRole
// in signaling.ts for why that needs an explicit signal message.
import { SignalingConnection, type ParticipantInfo, type SignalPayload, type VideoRole } from './signaling'
import type { ConferencePolicy } from '../conference/policy'
import { ConferenceRelay } from './relay'
import { addOpusDtx } from './sdp'

export interface RemoteParticipant {
  id: string
  username: string
  displayName: string
  avatar?: string
  /** Raised hand state carried in the participant list for late joiners. */
  hand?: boolean
}

export interface MeshCallHandlers {
  onLocalScreenTrack?: (track?: MediaStreamTrack) => void
  /** initialParticipantIds: who was already in the room at join time --
   * lets the caller show a "connecting" state until it has caught up with
   * them specifically, as opposed to peers who join later (nobody to catch
   * up with there, they arrive already-current). */
  onVideoSuppressed?: (suppressed: boolean) => void
  onPolicy?: (policy: ConferencePolicy) => void
  onSelfJoined?: (selfId: string, initialParticipantIds: string[]) => void
  onParticipantJoined?: (participant: RemoteParticipant) => void
  onParticipantLeft?: (id: string) => void
  onParticipantAudioTrack?: (id: string, track: MediaStreamTrack | undefined) => void
  onParticipantVideoTrack?: (id: string, role: VideoRole, track: MediaStreamTrack | undefined) => void
  onConnectionStateChange?: (id: string, state: RTCPeerConnectionState) => void
  /** Which kind of ICE candidate pair this link actually connected with --
   * ICE already tries direct paths before falling back to TURN relay on
   * its own (iceTransportPolicy stays 'all' unless force-relay is on), this
   * just reports which one won, per peer. */
  onCandidateTypeChange?: (id: string, type: 'p2p' | 'relay' | 'unknown') => void
  onReaction?: (from: string, emoji: string) => void
  onHand?: (from: string, raised: boolean) => void
  onError?: (message: string) => void
}

class PeerLink {
  readonly pc: RTCPeerConnection
  private readonly polite: boolean
  private makingOffer = false
  private ignoreOffer = false

  // Outgoing: one sender slot per video role.
  private readonly videoSenders = new Map<VideoRole, RTCRtpSender>()

  // Incoming: which role a remote MediaStream id represents (announced via
  // a 'video-role' signal message), tracks that arrived before their role
  // announcement did, and the currently-active track per role.
  private readonly remoteRoleByStreamId = new Map<string, VideoRole>()
  private readonly pendingTracksByStreamId = new Map<string, MediaStreamTrack[]>()
  private readonly remoteVideoTracks = new Map<VideoRole, MediaStreamTrack>()
  private statsIntervalId = 0
  private iceWatchdogId = 0

  constructor(
    private readonly selfId: string,
    readonly remoteId: string,
    iceServers: RTCIceServer[],
    forceRelay: boolean,
    localTracks: MediaStreamTrack[],
    private readonly sendSignal: (data: SignalPayload) => void,
    private readonly onAudioTrack: (track: MediaStreamTrack | undefined) => void,
    private readonly onVideoTrack: (role: VideoRole, track: MediaStreamTrack | undefined) => void,
    private readonly onStateChange: (state: RTCPeerConnectionState) => void,
    private readonly onCandidateTypeChange: (type: 'p2p' | 'relay' | 'unknown') => void,
  ) {
    this.polite = selfId > remoteId
    this.pc = new RTCPeerConnection({
      iceServers,
      iceTransportPolicy: forceRelay ? 'relay' : 'all',
    })

    for (const track of localTracks) this.pc.addTrack(track)

    this.pc.onnegotiationneeded = () => void this.negotiate()
    this.pc.onicecandidate = ({ candidate }) => {
      if (candidate) this.sendSignal({ type: 'ice-candidate', candidate: candidate.toJSON() })
    }
    this.pc.ontrack = (event) => this.handleTrack(event)
    this.pc.onconnectionstatechange = () => {
      const state = this.pc.connectionState
      const screen = this.videoSenders.get('screen')
      if (state === 'connected' && screen) limitScreenSender(screen)
      this.onStateChange(state)
    }

    // Safety net for a rare-but-real negotiation edge case: when both sides
    // happen to send an offer within the same race window (glare), the
    // polite side's setRemoteDescription() implicitly rolls back its own
    // in-flight local offer to accept the other one -- and that rollback
    // can leave ICE gathering for the (now-discarded) offer orphaned,
    // resulting in a connection that never exchanges enough candidates to
    // ever leave iceConnectionState 'new'/'checking' (confirmed: one
    // ice-candidate signal total in an entire stuck session, one-directional).
    // If that happens, force a clean restart rather than leaving the user
    // stuck until they manually reload.
    this.pc.oniceconnectionstatechange = () => {
      if (this.pc.iceConnectionState === 'connected' || this.pc.iceConnectionState === 'completed') {
        clearTimeout(this.iceWatchdogId)
      }
    }
    this.iceWatchdogId = window.setTimeout(() => {
      const state = this.pc.iceConnectionState
      if (state !== 'connected' && state !== 'completed') {
        console.warn(`[mesh] ICE stuck at '${state}' for peer=${remoteId} after 8s, forcing ICE restart`)
        this.pc.restartIce()
      }
    }, 8000)

    // 'all' (not forced to 'relay' unless forceRelay) already gathers both
    // direct and TURN-relay candidates and lets ICE settle on whichever
    // pair actually connects -- true P2P-with-automatic-fallback needs no
    // extra logic. This poll just reports which one it landed on, for the
    // connection-mode badge.
    this.statsIntervalId = window.setInterval(() => void this.pollCandidateType(), 3000)
  }

  private lastCandidateType: 'p2p' | 'relay' | 'unknown' = 'unknown'
  private lastBitrate = 0

  /**
   * The bandwidth this link can actually carry right now, in bits per second.
   * Prefers the WebRTC estimator (`availableOutgoingBitrate`) and falls back to
   * the observed send rate plus the packet-loss estimate, so a settled link
   * still reports a usable number. Used only as a hint before broadcasting.
   */
  getAvailableBitrate(): number {
    return this.lastBitrate
  }

  private async pollCandidateType() {
    const stats = await this.pc.getStats()
    const candidates = new Map<string, string>()
    stats.forEach((r) => {
      if (r.type === 'local-candidate') candidates.set(r.id, r.candidateType)
    })
    let localType: string | undefined
    let available = 0
    let sendRate = 0
    let sendLoss = 0
    stats.forEach((r) => {
      if (r.type === 'candidate-pair' && r.state === 'succeeded' && r.nominated) {
        localType = candidates.get(r.localCandidateId)
        // The estimator's view of the usable capacity of the nominated pair.
        if (typeof r.availableOutgoingBitrate === 'number') available = r.availableOutgoingBitrate
      }
      if (r.type === 'outbound-rtp') {
        if (typeof r.targetBitrate === 'number' && r.targetBitrate > sendRate) sendRate = r.targetBitrate
        if (typeof r.fractionLost === 'number' && r.fractionLost > sendLoss) sendLoss = r.fractionLost
      }
    })
    // A congested link (loss > 10%) cannot be trusted at its raw estimate.
    const usable = sendLoss > 0.1 ? available * (1 - sendLoss) : available
    this.lastBitrate = Math.max(0, Math.round(usable || sendRate))
    const type = localType === 'relay' ? 'relay' : localType ? 'p2p' : 'unknown'
    if (type !== this.lastCandidateType) {
      this.lastCandidateType = type
      this.onCandidateTypeChange(type)
    }
  }

  private handleTrack(event: RTCTrackEvent) {
    const track = event.track

    if (track.kind === 'audio') {
      this.onAudioTrack(track)
      const clear = () => this.onAudioTrack(undefined)
      track.addEventListener('ended', clear)
      return
    }

    const streamId = event.streams[0]?.id
    const knownRole = streamId ? this.remoteRoleByStreamId.get(streamId) : undefined
    if (knownRole) {
      this.setRemoteVideoTrack(knownRole, track)
    } else if (streamId) {
      // The 'video-role' message for this stream hasn't arrived yet -- it
      // travels over the same (fast, ordered) signaling WS and should beat
      // the media path here in practice, but don't assume it always will.
      const pending = this.pendingTracksByStreamId.get(streamId) ?? []
      pending.push(track)
      this.pendingTracksByStreamId.set(streamId, pending)
    }

    // Clearing on 'ended' only -- a remote peer stopping their camera/screen
    // share is already handled deterministically via the explicit
    // 'video-role' signal (streamId: null, see handleSignal below). 'mute'
    // is NOT a reliable signal for that: a freshly arrived remote video
    // track commonly fires a spurious 'mute' before its first frame has
    // decoded, and with no 'unmute' handler that permanently hid the tile
    // (confirmed: this is why screen share never appeared for peers).
    track.addEventListener('ended', () => this.clearRemoteVideoTrackByInstance(track))
  }

  private setRemoteVideoTrack(role: VideoRole, track: MediaStreamTrack) {
    this.remoteVideoTracks.set(role, track)
    this.onVideoTrack(role, track)
  }

  private clearRemoteVideoTrackByInstance(track: MediaStreamTrack) {
    for (const [role, existing] of this.remoteVideoTracks) {
      if (existing === track) {
        this.remoteVideoTracks.delete(role)
        this.onVideoTrack(role, undefined)
      }
    }
  }

  private async negotiate() {
    try {
      this.makingOffer = true
      const offer = await this.pc.createOffer()
      // A remote offer can arrive (and get applied via setRemoteDescription
      // in handleSignal below) while createOffer() above was still
      // in-flight -- this is completely normal "glare" that perfect
      // negotiation exists to handle: our own outgoing offer is moot once
      // that happens (the remote offer gets answered instead), so bail
      // without touching setLocalDescription rather than letting it throw
      // InvalidStateError (have-remote-offer rejects a local *offer*, only
      // a local *answer* is valid from that state). No `await` between
      // this check and setLocalDescription below, so nothing else can run
      // in between -- this fully closes the race, not just narrows it.
      if (this.pc.signalingState !== 'stable') return
      offer.sdp = addOpusDtx(offer.sdp ?? '')
      await this.pc.setLocalDescription(offer)
      this.sendSignal({ type: 'offer', sdp: this.pc.localDescription! })
    } catch (err) {
      console.error('negotiation failed', err)
    } finally {
      this.makingOffer = false
    }
  }

  async handleSignal(data: SignalPayload) {
    if (data.type === 'offer' || data.type === 'answer') {
      const description = data.sdp
      const offerCollision = description.type === 'offer' && (this.makingOffer || this.pc.signalingState !== 'stable')
      this.ignoreOffer = !this.polite && offerCollision
      if (this.ignoreOffer) return

      await this.pc.setRemoteDescription(description)
      if (description.type === 'offer') {
        const answer = await this.pc.createAnswer()
        // Same glare risk in reverse: a second remote offer could in
        // principle land and get applied while createAnswer() above was
        // in flight, moving us out of have-remote-offer before this
        // answer is ready to commit -- same "check right before the
        // no-await commit point" fix as negotiate() above.
        if (this.pc.signalingState !== 'have-remote-offer') return
        answer.sdp = addOpusDtx(answer.sdp ?? '')
        await this.pc.setLocalDescription(answer)
        this.sendSignal({ type: 'answer', sdp: this.pc.localDescription! })
      }
    } else if (data.type === 'ice-candidate') {
      try {
        await this.pc.addIceCandidate(data.candidate)
      } catch (err) {
        if (!this.ignoreOffer) throw err
      }
    } else if (data.type === 'video-role') {
      if (data.streamId === null) {
        const track = this.remoteVideoTracks.get(data.role)
        if (track) this.clearRemoteVideoTrackByInstance(track)
        return
      }
      this.remoteRoleByStreamId.set(data.streamId, data.role)
      const pending = this.pendingTracksByStreamId.get(data.streamId)
      if (pending) {
        this.pendingTracksByStreamId.delete(data.streamId)
        for (const track of pending) this.setRemoteVideoTrack(data.role, track)
      }
    }
  }

  setVideoSource(role: VideoRole, track: MediaStreamTrack, stream: MediaStream) {
    const existing = this.videoSenders.get(role)
    if (existing) {
      void existing.replaceTrack(track)
    } else {
      const sender = this.pc.addTrack(track, stream)
      this.videoSenders.set(role, sender)
      if (role === 'screen') limitScreenSender(sender)
    }
    this.sendSignal({ type: 'video-role', role, streamId: stream.id })
  }

  removeVideoSource(role: VideoRole) {
    const sender = this.videoSenders.get(role)
    if (!sender) return
    this.pc.removeTrack(sender)
    this.videoSenders.delete(role)
    this.sendSignal({ type: 'video-role', role, streamId: null })
  }

  close() {
    clearInterval(this.statsIntervalId)
    clearTimeout(this.iceWatchdogId)
    this.pc.close()
  }
}

export class MeshCall {
  private signaling: SignalingConnection
  private media?: ConferenceRelay
  private screenRelay?: ConferenceRelay
  private microphone = true
  private receiveVideo = true
  private denyVideoFor = new Set<string>()
  private peers = new Map<string, PeerLink>()
  private iceServers: RTCIceServer[] = []
  private selfId = ''
  private localTracks: MediaStreamTrack[]
  private videoSources = new Map<VideoRole, { track: MediaStreamTrack; stream: MediaStream }>()

  constructor(
    private room: string,
    displayName: string,
    localStream: MediaStream,
    private forceRelay: boolean,
    private handlers: MeshCallHandlers,
    create = false,
    limited = false,
    invitation?: string,
    title?: string,
  ) {
    this.localTracks = localStream.getTracks()
    this.microphone = this.localTracks.some((track) => track.kind === 'audio' && track.enabled)
    this.signaling = new SignalingConnection(room, displayName, create, limited, invitation, title)
    this.wireSignaling()
  }

  private wireSignaling() {
    this.signaling.on('joined', (msg) => {
      this.selfId = msg.selfId
      this.iceServers = msg.iceServers ?? []
      if (msg.policy?.limited) {
        this.media = new ConferenceRelay(this.room, this.selfId, this.iceServers, this.handlers)
        this.media.setVideoReception(this.receiveVideo)
        this.syncRelay()
        for (const [role, source] of this.videoSources) this.media.setTrack(role, source.track)
      } else if (msg.policy) {
        this.screenRelay = new ConferenceRelay(this.room, this.selfId, this.iceServers, this.handlers, true)
        this.screenRelay.setVideoReception(this.receiveVideo)
      }
      if (msg.policy) this.handlers.onPolicy?.(msg.policy)
      this.handlers.onSelfJoined?.(
        msg.selfId,
        msg.participants.map((p) => p.id),
      )
      for (const participant of msg.participants) this.linkTo(participant)
    })
    this.signaling.on('conference-policy', (policy) => this.handlers.onPolicy?.(policy))
    this.signaling.on('peer-joined', (participant) => this.linkTo(participant))
    this.signaling.on('peer-left', (id) => {
      this.media?.remove(id)
      this.screenRelay?.remove(id)
      this.denyVideoFor.delete(id)
      this.peers.get(id)?.close()
      this.peers.delete(id)
      this.handlers.onParticipantLeft?.(id)
    })
    this.signaling.on('signal', (from, data) => {
      if (data.type === 'video-preference') {
        const link = this.peers.get(from)
        if (!link) return
        if (data.receive) {
          this.denyVideoFor.delete(from)
          for (const [role, source] of this.videoSources) link.setVideoSource(role, source.track, source.stream)
        } else {
          this.denyVideoFor.add(from)
          for (const role of this.videoSources.keys()) link.removeVideoSource(role)
        }
        return
      }
      void this.peers.get(from)?.handleSignal(data).catch(() => {})
    })
    this.signaling.on('reaction', (from, emoji) => this.handlers.onReaction?.(from, emoji))
    this.signaling.on('hand', (from, raised) => this.handlers.onHand?.(from, raised))
    this.signaling.on('error', (message) => this.handlers.onError?.(message))
  }

  private linkTo(participant: ParticipantInfo) {
    this.handlers.onParticipantJoined?.(participant)
    if (this.media) {
      this.media.add(participant.id)
      return
    }

    this.screenRelay?.add(participant.id)
    const link = new PeerLink(
      this.selfId,
      participant.id,
      this.iceServers,
      this.forceRelay,
      this.localTracks,
      (data) => this.signaling.sendSignal(participant.id, data),
      (track) => this.handlers.onParticipantAudioTrack?.(participant.id, track),
      (role, track) => this.handlers.onParticipantVideoTrack?.(participant.id, role, this.receiveVideo ? track : undefined),
      (state) => this.handlers.onConnectionStateChange?.(participant.id, state),
      (type) => this.handlers.onCandidateTypeChange?.(participant.id, type),
    )
    this.peers.set(participant.id, link)
    if (!this.receiveVideo) this.signaling.sendSignal(participant.id, { type: 'video-preference', receive: false })
    for (const [role, { track, stream }] of this.videoSources) {
      link.setVideoSource(role, track, stream)
    }
  }

  setVideoReception(receive: boolean) {
    if (this.receiveVideo === receive) return
    this.receiveVideo = receive
    this.media?.setVideoReception(receive)
    this.screenRelay?.setVideoReception(receive)
    for (const id of this.peers.keys()) {
      this.signaling.sendSignal(id, { type: 'video-preference', receive })
      if (!receive) {
        this.handlers.onParticipantVideoTrack?.(id, 'camera', undefined)
        this.handlers.onParticipantVideoTrack?.(id, 'screen', undefined)
      }
    }
  }

  /** Emoji reaction to the whole room; the sender shows it locally itself. */
  sendReaction(emoji: string) {
    this.signaling.sendReaction(emoji)
  }

  setHand(raised: boolean) {
    this.signaling.sendHand(raised)
  }

  monitorOwnScreen(enabled: boolean) {
    (this.media ?? this.screenRelay)?.setOwnScreenMonitoring(enabled)
  }

  setMicrophoneEnabled(enabled: boolean) {
    this.microphone = enabled
    this.syncRelay()
  }

  private syncRelay() {
    this.media?.setTrack('audio', this.microphone ? this.localTracks.find(track => track.kind === 'audio') : undefined)
  }

  /** Starts sending audio or replaces the current microphone track. */
  replaceAudioTrack(newTrack: MediaStreamTrack) {
    this.localTracks = [newTrack, ...this.localTracks.filter((t) => t.kind !== 'audio')]
    this.syncRelay()
    for (const link of this.peers.values()) {
      const sender = link.pc.getSenders().find((s) => s.track?.kind === 'audio')
      if (sender) void sender.replaceTrack(newTrack)
      else link.pc.addTrack(newTrack)
    }
  }

  /**
   * The worst link among the current peers: a broadcast has to fit everyone,
   * so the smallest available bitrate is what matters, not the average. Zero
   * when there is nobody to send to (a hint of "unknown", not "no bandwidth").
   */
  availableBroadcastBitrate(): number {
    let worst = 0
    for (const link of this.peers.values()) {
      const rate = link.getAvailableBitrate()
      if (rate > 0 && (worst === 0 || rate < worst)) worst = rate
    }
    return worst
  }

  /** Starts sending (or replaces) the given video role -- 'camera' and
   * 'screen' are independent and can both be active at once. */
  setVideoSource(role: VideoRole, track: MediaStreamTrack, stream: MediaStream) {
    this.videoSources.set(role, { track, stream })
    this.media?.setTrack(role, track)
    for (const [id, link] of this.peers) {
      if (!this.denyVideoFor.has(id)) link.setVideoSource(role, track, stream)
    }
  }

  removeVideoSource(role: VideoRole) {
    this.videoSources.delete(role)
    this.media?.setTrack(role)
    for (const link of this.peers.values()) link.removeVideoSource(role)
  }

  close() {
    this.media?.close()
    this.screenRelay?.close()
    for (const link of this.peers.values()) link.close()
    this.peers.clear()
    this.videoSources.clear()
    this.signaling.close()
  }
}
