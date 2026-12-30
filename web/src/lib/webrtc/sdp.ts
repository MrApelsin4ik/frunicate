// Enables Opus DTX (discontinuous transmission): the sender stops emitting
// RTP packets during silence instead of continuously sending audio, which is
// exactly the "don't send noise all the time" behavior we want, and it's
// built into the codec -- no custom VAD needed.
export function addOpusDtx(sdp: string): string {
  const opusMatch = sdp.match(/a=rtpmap:(\d+) opus\/48000/i)
  if (!opusMatch) return sdp
  const payloadType = opusMatch[1]
  const fmtpRe = new RegExp(`(a=fmtp:${payloadType} .*)`)
  return sdp.replace(fmtpRe, (line) => (line.includes('usedtx') ? line : `${line};usedtx=1`))
}
