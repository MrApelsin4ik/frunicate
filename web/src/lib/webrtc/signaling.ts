import type { ConferencePolicy } from '../conference/policy'

// Thin typed wrapper around the /ws signaling connection. Knows nothing
// about WebRTC itself -- mesh.ts drives PeerConnections using the events
// this emits.
export interface ParticipantInfo {
  id: string
  username: string
  displayName: string
  avatar?: string
  hand?: boolean
}

export type VideoRole = 'camera' | 'screen'

export type SignalPayload =
  | { type: 'offer'; sdp: RTCSessionDescriptionInit }
  | { type: 'answer'; sdp: RTCSessionDescriptionInit }
  | { type: 'ice-candidate'; candidate: RTCIceCandidateInit }
  | { type: 'video-preference'; receive: boolean }
  // WebRTC has no built-in way to say "this video track is the screen share,
  // that one is the camera" -- msid isn't a reliable app-level channel for
  // it, so we say it explicitly. streamId: null means the role was removed.
  | { type: 'video-role'; role: VideoRole; streamId: string | null }

interface JoinedMessage {
  type: 'joined'
  selfId: string
  iceServers: RTCIceServer[]
  participants: ParticipantInfo[]
  policy?: ConferencePolicy
}
interface PeerJoinedMessage extends ParticipantInfo {
  type: 'peer-joined'
}
interface PeerLeftMessage {
  type: 'peer-left'
  id: string
}
interface SignalMessage {
  type: 'signal'
  from: string
  data: SignalPayload
}
interface ErrorMessage {
  type: 'error'
  message: string
}

interface PolicyMessage { type: 'conference-policy'; policy: ConferencePolicy }
// Transient conference reaction: one emoji from one participant, shown for a
// moment. Not part of SignalPayload because it is not WebRTC signalling.
interface ReactionMessage { type: 'reaction'; from: string; emoji: string }
// Hand raise is a state, not an event: it stays up until lowered or the
// participant leaves.
interface HandMessage { type: 'hand'; from: string; raised: boolean }

type InboundMessage = PolicyMessage | JoinedMessage | PeerJoinedMessage | PeerLeftMessage | SignalMessage | ErrorMessage | ReactionMessage | HandMessage

export interface SignalingEvents {
  'conference-policy': (policy: ConferencePolicy) => void
  joined: (msg: JoinedMessage) => void
  'peer-joined': (participant: ParticipantInfo) => void
  'peer-left': (id: string) => void
  signal: (from: string, data: SignalPayload) => void
  reaction: (from: string, emoji: string) => void
  hand: (from: string, raised: boolean) => void
  error: (message: string) => void
  closed: () => void
}

export class SignalingConnection {
  private ws: WebSocket
  private listeners: Partial<SignalingEvents> = {}

  constructor(room: string, displayName: string, create: boolean, limited: boolean, invitation?: string, title?: string) {
    const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:'
    this.ws = new WebSocket(`${protocol}//${location.host}/ws`)
    this.ws.onopen = () => {
      this.ws.send(JSON.stringify({ type: 'join', room, displayName, create, limited, invitation, title }))
    }
    this.ws.onmessage = (event) => this.handleMessage(JSON.parse(event.data) as InboundMessage)
    this.ws.onclose = () => this.listeners.closed?.()
  }

  on<K extends keyof SignalingEvents>(event: K, cb: SignalingEvents[K]) {
    this.listeners[event] = cb
  }

  sendSignal(to: string, data: SignalPayload) {
    if (this.ws.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify({ type: 'signal', to, data }))
  }

  sendReaction(emoji: string) {
    if (this.ws.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify({ type: 'reaction', emoji }))
  }

  sendHand(raised: boolean) {
    if (this.ws.readyState === WebSocket.OPEN) this.ws.send(JSON.stringify({ type: 'hand', raised }))
  }

  close() {
    if (this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify({ type: 'leave' }))
    }
    this.ws.close()
  }

  private handleMessage(msg: InboundMessage) {
    switch (msg.type) {
      case 'joined':
        this.listeners.joined?.(msg)
        break
      case 'conference-policy':
        this.listeners['conference-policy']?.(msg.policy)
        break
      case 'peer-joined':
        this.listeners['peer-joined']?.(msg)
        break
      case 'peer-left':
        this.listeners['peer-left']?.(msg.id)
        break
      case 'signal':
        this.listeners.signal?.(msg.from, msg.data)
        break
      case 'reaction':
        this.listeners.reaction?.(msg.from, msg.emoji)
        break
      case 'hand':
        this.listeners.hand?.(msg.from, msg.raised)
        break
      case 'error':
        this.listeners.error?.(msg.message)
        break
    }
  }
}
