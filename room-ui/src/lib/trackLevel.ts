// Measure before the user's volume control. Weight 250 ms windows by energy so
// a fade or a quiet bridge cannot drag the track reference down.
export class TrackLevel {
  private frames = 0
  private energy = 0
  private active = 0
  private power = 0
  private weightedPower = 0
  private gain = 0.63
  private target = 0.63
  private peak = 0

  process(left: Float32Array, right: Float32Array, outL: Float32Array, outR: Float32Array, rate: number) {
    const attack = 1 / (0.04 * rate)
    const release = 1 / (0.8 * rate)
    const decay = 1 - 1 / (0.15 * rate)
    for (let i = 0; i < left.length; i++) {
      const l = left[i]!
      const r = right[i]!
      this.energy += (l * l + r * r) / 2
      if (++this.frames >= rate / 4) {
        const p = this.energy / this.frames
        this.frames = this.energy = 0
        if (p > 0.000032) {
          this.power += p
          this.weightedPower += p * p
          // Aim for -18 dBFS RMS. Wait for 1.5 s of music before boosting.
          const ceiling = ++this.active >= 6 ? 2 : 1
          this.target = Math.max(0.125, Math.min(ceiling, 0.126 * Math.sqrt(this.power / this.weightedPower)))
        }
      }
      this.gain += (this.target - this.gain) * (this.target < this.gain ? attack : release)
      this.peak = Math.max(this.peak * decay, Math.abs(l), Math.abs(r))
      const gain = Math.min(this.gain, 0.98 / this.peak)
      outL[i] = l * gain
      outR[i] = r * gain
    }
  }
}

declare const sampleRate: number
declare class AudioWorkletProcessor { readonly port: MessagePort }
declare function registerProcessor(name: string, processor: typeof AudioWorkletProcessor): void

if (typeof AudioWorkletProcessor !== 'undefined') {
  registerProcessor('track-level', class extends AudioWorkletProcessor {
    private level: TrackLevel | null = new TrackLevel()
    constructor() {
      super()
      this.port.onmessage = ({ data }) => { this.level = data === 'dispose' ? null : new TrackLevel() }
    }
    process(inputs: Float32Array[][], outputs: Float32Array[][]) {
      if (!this.level) return false
      const input = inputs[0]!
      const output = outputs[0]!
      if (input[0]) this.level.process(input[0], input[1] ?? input[0], output[0]!, output[1]!, sampleRate)
      return true
    }
  })
}
