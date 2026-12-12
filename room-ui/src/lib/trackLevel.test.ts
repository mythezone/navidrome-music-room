import { expect, it } from 'vitest'
import { TrackLevel } from './trackLevel'

function play(level: TrackLevel, amplitude: number, seconds = 6) {
  const left = new Float32Array(8000 * seconds).fill(amplitude)
  const right = new Float32Array(left.length).fill(-amplitude)
  level.process(left, right, left, right, 8000)
  expect(right.at(-1)).toBeCloseTo(-left.at(-1)!, 6)
  return left.at(-1)!
}

it('matches tracks 16 dB apart, including opposite-phase stereo', () => {
  expect(play(new TrackLevel(), 0.5)).toBeCloseTo(0.126, 3)
  expect(play(new TrackLevel(), 0.08)).toBeCloseTo(0.126, 3)
})

it('ignores silence, preserves a quiet bridge and limits boosts and peaks', () => {
  const level = new TrackLevel()
  expect(play(level, 0.4)).toBeCloseTo(0.126, 3)
  expect(play(level, 0)).toBe(0)
  expect(play(level, 0.04)).toBeCloseTo(0.0126, 3)
  const quiet = new TrackLevel()
  expect(play(quiet, 0.01)).toBeLessThanOrEqual(0.02)
  expect(play(quiet, 1, 1 / 8000)).toBeLessThan(1)
})
