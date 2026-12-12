import { TrackLevel } from './trackLevel'
import processorUrl from './trackLevel.ts?worker&url'

export function connectLoudness(
  context: AudioContext, input: AudioNode, audio: HTMLAudioElement, enabled: boolean, volume = 1,
) {
  const output = context.createGain()
  output.gain.value = enabled ? 0.63 * volume : volume
  output.connect(context.destination)
  input.connect(output)
  audio.volume = 1
  let disposed = false
  let node: AudioWorkletNode | ScriptProcessorNode | undefined
  let level = new TrackLevel()

  function reset() {
    level = new TrackLevel()
    if (node && 'port' in node) node.port.postMessage('reset')
  }

  function route() {
    input.disconnect()
    node?.disconnect()
    output.gain.value = volume
    if (enabled && node) {
      input.connect(node)
      node.connect(output)
    } else input.connect(output)
  }

  async function install() {
    if (context.audioWorklet) {
      try {
        await context.audioWorklet.addModule(processorUrl)
        if (disposed) return
        const worklet = new AudioWorkletNode(context, 'track-level', { outputChannelCount: [2] })
        worklet.onprocessorerror = () => {
          if (disposed) return
          worklet.disconnect()
          node = undefined
          route()
        }
        node = worklet
        route()
        return
      } catch { /* Local HTTP and some embedded browsers lack worklets. */ }
    }
    if (disposed || !context.createScriptProcessor) return
    const script = context.createScriptProcessor(2048, 2, 2)
    script.onaudioprocess = ({ inputBuffer, outputBuffer }) => {
      level.process(inputBuffer.getChannelData(0), inputBuffer.getChannelData(1),
        outputBuffer.getChannelData(0), outputBuffer.getChannelData(1), context.sampleRate)
    }
    node = script
    route()
  }

  audio.addEventListener('loadstart', reset)
  void install().catch(() => { /* Keep the direct connection. */ }).finally(() => {
    if (!disposed && !node) output.gain.value = volume
  })
  return {
    setVolume(value: number) { volume = output.gain.value = value },
    setEnabled(value: boolean) {
      enabled = value
      reset()
      route()
    },
    dispose() {
      disposed = true
      audio.removeEventListener('loadstart', reset)
      if (node && 'port' in node) node.port.postMessage('dispose')
      input.disconnect()
      node?.disconnect()
      output.disconnect()
    },
  }
}
