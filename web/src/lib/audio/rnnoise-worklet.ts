// @ts-nocheck -- runs in AudioWorkletGlobalScope, a different runtime than
// the rest of the app; typing it against DOM lib would fight the ambient
// AudioWorkletProcessor/registerProcessor globals for no real benefit here.
//
// AudioWorkletGlobalScope has no `self` (unlike Window/DedicatedWorker), but
// the emscripten-generated RNNoise glue code references it unconditionally
// while detecting its environment. Shimming it before that module ever
// evaluates -- and importing it dynamically so this shim actually runs
// first, since static imports execute before any of this module's own
// top-level code -- avoids a ReferenceError that would otherwise stop
// `registerProcessor` from ever being reached.
if (typeof self === 'undefined') {
  globalThis.self = globalThis
}
// One of @jitsi/rnnoise-wasm's two build variants (the inlined-wasm "sync"
// one, used here) unconditionally reads self.location.href to compute its
// own script directory -- unlike the other variant, it isn't gated behind
// an environment check, so it runs even where `location` plain doesn't
// exist. AudioWorkletGlobalScope has no `location` at all (unlike Window or
// DedicatedWorkerGlobalScope), so this threw "Cannot read properties of
// undefined (reading 'href')" before RNNoise ever got a chance to load,
// silently falling back to unprocessed audio every time.
//
// A plain string literal, not import.meta.url: Vite's worker bundler
// rewrites import.meta.url references into self.location.href for this
// output target, which would recreate the exact crash this is fixing
// (self.location.href read before self.location exists). The wasm binary
// is inlined as base64 in this build variant, so no real file fetch ever
// depends on this value being a real URL -- it only needs to exist.
if (typeof self.location === 'undefined') {
  self.location = { href: '' }
}

// Buffers incoming audio into 480-sample (10ms @ 48kHz) frames, the block
// size RNNoise requires, denoises each with the WASM module, and emits the
// result with a small (<10ms) warm-up latency. When disabled, audio passes
// through untouched.
const FRAME_SIZE = 480
const PCM_SCALE = 32768

class RNNoiseProcessor extends AudioWorkletProcessor {
  enabled = true
  ready = false
  module = null
  state = 0
  inPtr = 0
  outPtr = 0
  inputQueue = []
  outputQueue = []

  constructor() {
    super()
    this.port.onmessage = (event) => {
      if (event.data?.type === 'set-enabled') this.enabled = event.data.enabled
    }
    import('@jitsi/rnnoise-wasm')
      .then(({ createRNNWasmModuleSync }) => createRNNWasmModuleSync())
      .then((mod) => {
        this.module = mod
        this.state = mod._rnnoise_create(0)
        this.inPtr = mod._malloc(FRAME_SIZE * 4)
        this.outPtr = mod._malloc(FRAME_SIZE * 4)
        this.ready = true
      })
      .catch((err) => console.error('[rnnoise-worklet] failed to load wasm module', err))
  }

  process(inputs, outputs) {
    const input = inputs[0]?.[0]
    const output = outputs[0]?.[0]
    if (!input || !output) return true

    if (!this.enabled || !this.ready) {
      output.set(input)
      return true
    }

    for (let i = 0; i < input.length; i++) this.inputQueue.push(input[i])

    while (this.inputQueue.length >= FRAME_SIZE) {
      const frame = this.inputQueue.splice(0, FRAME_SIZE)
      const heap = this.module.HEAPF32
      const inOffset = this.inPtr / 4
      for (let i = 0; i < FRAME_SIZE; i++) heap[inOffset + i] = frame[i] * PCM_SCALE
      this.module._rnnoise_process_frame(this.state, this.outPtr, this.inPtr)
      const outOffset = this.outPtr / 4
      for (let i = 0; i < FRAME_SIZE; i++) this.outputQueue.push(heap[outOffset + i] / PCM_SCALE)
    }

    if (this.outputQueue.length >= output.length) {
      output.set(this.outputQueue.splice(0, output.length))
    } else {
      output.fill(0)
    }

    return true
  }
}

registerProcessor('rnnoise-processor', RNNoiseProcessor)
