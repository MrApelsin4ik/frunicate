export interface BroadcastStream {
  hasAudio: boolean
  hasVideo: boolean
  username: string
  session: string
  publication: string
}

export interface BroadcastStatus {
  canPublish: boolean
  publishing: boolean
  /** This account already broadcasts from another device/session. */
  publishingElsewhere?: boolean
  /** Server egress cap in Mbit/s; only profiles at or below it are offerable. */
  egressMbps?: number
  streams: BroadcastStream[]
}

export interface BroadcastPlayer {
  username: string
  stream?: MediaStream
  error?: string
}
