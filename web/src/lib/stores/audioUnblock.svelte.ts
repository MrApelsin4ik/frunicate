// The bare `autoplay` HTML attribute gives zero visibility into whether
// playback actually started -- if the browser's autoplay policy blocks a
// remote participant's <audio> element (which can happen even well after a
// user gesture, depending on browser/heuristics), it just silently never
// plays. No error, no warning, and the WebRTC receive pipeline downstream
// of it can end up doing no decode work at all since nothing is pulling
// frames -- indistinguishable from "no audio arrived" without this.
class AudioUnblockStore {
  blocked = $state(false)
}

export const audioUnblock = new AudioUnblockStore()
