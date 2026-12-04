import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { backoffMs, contentArea, findPacket, insertPacket, parsePacket, type Packet } from './overlay.ts'

const packet = (time: number) => ({ time }) as Packet

test('parsePacket', () => {
  const msg = {
    camera_id: 'c', frame_seq: 1, timestamp: '2026-12-04T07:55:21.471Z', occupancy: {}, tracks: [],
  }
  assert.equal(parsePacket(JSON.stringify(msg))?.time, Date.UTC(2026, 11, 4, 7, 55, 21, 471))
  for (const bad of ['x', 'null', '{}', JSON.stringify({ ...msg, timestamp: 'x' })]) {
    assert.equal(parsePacket(bad), null)
  }
})

test('insertPacket keeps order and a 60 s window', () => {
  const buf: Packet[] = []
  for (const t of [1000, 3000, 2000]) insertPacket(buf, packet(t))
  assert.deepEqual(buf.map((p) => p.time), [1000, 2000, 3000])
  insertPacket(buf, packet(62_000))
  assert.deepEqual(buf.map((p) => p.time), [2000, 3000, 62_000])
})

test('findPacket takes the nearest within tolerance', () => {
  const buf = [packet(1000), packet(1125)]
  assert.equal(findPacket(buf, 1100, 8), buf[1])
  assert.equal(findPacket(buf, 850, 8), buf[0])
  assert.equal(findPacket(buf, 849, 8), null)
  assert.equal(findPacket(buf, 400, 1), buf[0])
  assert.equal(findPacket([], 0, 8), null)
})

test('contentArea letterboxes', () => {
  assert.deepEqual(contentArea(640, 640, 1280, 720), { x: 0, y: 140, w: 640, h: 360 })
  assert.deepEqual(contentArea(1000, 360, 1280, 720), { x: 180, y: 0, w: 640, h: 360 })
})

test('backoffMs', () => {
  assert.deepEqual([0, 1, 2, 3, 4, 50].map(backoffMs), [1000, 2000, 4000, 8000, 10000, 10000])
})

test('contract example parses', () => {
  const url = new URL('../../../testdata/contracts/overlay.json', import.meta.url)
  let data: string
  try {
    data = readFileSync(url, 'utf8')
  } catch {
    return // testdata is outside the Docker build context
  }
  assert.ok(parsePacket(data))
})
