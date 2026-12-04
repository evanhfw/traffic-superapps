// All requests are same-origin relative paths (spec 9.4.1).
import type { Camera } from '../types/telemetry'

async function getJSON<T>(path: string, signal?: AbortSignal): Promise<T> {
  const res = await fetch(path, { signal })
  if (!res.ok) {
    const body = await res.json().catch(() => null)
    throw new Error(body?.error ?? `HTTP ${res.status}`)
  }
  return res.json()
}

export const listCameras = (signal?: AbortSignal) => getJSON<Camera[]>('/api/cameras', signal)

export const hlsUrl = (cameraId: string) => `/hls/${encodeURIComponent(cameraId)}/index.m3u8`

export const overlayUrl = (cameraId: string) =>
  `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws/overlay/${encodeURIComponent(cameraId)}`
