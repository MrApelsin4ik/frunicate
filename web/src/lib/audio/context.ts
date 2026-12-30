// One shared AudioContext for all remote participant gain/output routing,
// rather than one per tile -- cheaper and avoids the browser's per-page
// AudioContext limits.
let ctx: AudioContext | null = null

export function getSharedAudioContext(): AudioContext {
  if (!ctx) ctx = new AudioContext()
  if (ctx.state === 'suspended') void ctx.resume()
  return ctx
}
