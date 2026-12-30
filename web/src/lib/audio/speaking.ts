// Lightweight "is this audio source currently speaking" detector, shared by
// ParticipantTile (remote) and CallView (self) so the green speaking outline
// behaves identically everywhere. Taps an existing AudioNode rather than
// owning a MediaStream/track itself -- callers already have one wired up
// for gain/playback and this just listens in on it.
const SPEAKING_THRESHOLD = 0.04
// Hysteresis so brief dips (word gaps, plosives) don't flicker the outline.
const SPEAKING_RELEASE_MS = 300

export function watchSpeaking(ctx: AudioContext, source: AudioNode, onChange: (speaking: boolean) => void): () => void {
  const analyser = ctx.createAnalyser()
  analyser.fftSize = 512
  source.connect(analyser)

  const data = new Uint8Array(analyser.fftSize)
  let rafId = 0
  let speaking = false
  let lastAboveAt = 0

  const tick = () => {
    analyser.getByteTimeDomainData(data)
    let sumSquares = 0
    for (const v of data) {
      const centered = (v - 128) / 128
      sumSquares += centered * centered
    }
    const rms = Math.sqrt(sumSquares / data.length)
    const now = performance.now()
    if (rms > SPEAKING_THRESHOLD) lastAboveAt = now
    const shouldSpeak = now - lastAboveAt < SPEAKING_RELEASE_MS
    if (shouldSpeak !== speaking) {
      speaking = shouldSpeak
      onChange(speaking)
    }
    rafId = requestAnimationFrame(tick)
  }
  tick()

  return () => {
    cancelAnimationFrame(rafId)
    try {
      source.disconnect(analyser)
    } catch {
      // source may already be disconnected/torn down by the caller
    }
  }
}
