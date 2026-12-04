// Pure overlay logic (spec 9.4.2). No DOM or React here.
import type { OverlayMsg } from '../types/telemetry'

export interface Packet {
  time: number // frame timestamp, epoch ms
  msg: OverlayMsg
}

const KEEP_MS = 60_000

export function parsePacket(data: string): Packet | null {
  try {
    const msg = JSON.parse(data) as OverlayMsg
    const time = Date.parse(msg.timestamp)
    if (Number.isNaN(time) || !Array.isArray(msg.tracks) || !msg.occupancy) return null
    return { time, msg }
  } catch {
    return null
  }
}

/** Inserts in timestamp order and drops packets older than 60 s relative to the newest. Mutates buf. */
export function insertPacket(buf: Packet[], p: Packet): void {
  let i = buf.length
  while (i > 0 && buf[i - 1].time > p.time) i--
  buf.splice(i, 0, p)
  const oldest = buf[buf.length - 1].time - KEEP_MS
  while (buf[0].time < oldest) buf.shift()
}

/** The packet closest to now, or null if even that one is further than max(150, 600 / fps) ms. */
export function findPacket(buf: Packet[], now: number, fps: number): Packet | null {
  let best: Packet | null = null
  for (const p of buf) {
    if (!best || Math.abs(p.time - now) < Math.abs(best.time - now)) best = p
  }
  return best && Math.abs(best.time - now) <= Math.max(150, 600 / fps) ? best : null
}

/** Content area of an object-fit: contain video inside its element. */
export function contentArea(elW: number, elH: number, vw: number, vh: number) {
  const s = Math.min(elW / vw, elH / vh)
  return { x: (elW - vw * s) / 2, y: (elH - vh * s) / 2, w: vw * s, h: vh * s }
}

/** Reconnect delay: 1, 2, 4, 8, then 10 s. */
export const backoffMs = (attempt: number) => Math.min(10_000, 1000 * 2 ** attempt)
