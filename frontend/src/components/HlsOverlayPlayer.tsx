// Live video with synchronized detection overlay (spec 9.4.2).
import Hls from 'hls.js'
import { useEffect, useRef } from 'react'
import { hlsUrl, overlayUrl } from '../lib/api'
import { backoffMs, contentArea, findPacket, insertPacket, parsePacket, type Packet } from '../lib/overlay'
import type { OverlayMsg } from '../types/telemetry'

interface Props {
  cameraId: string
  fps: number // effective fps: min(target_fps, source_fps)
  aspectRatio?: string
}

export default function HlsOverlayPlayer({ cameraId, fps, aspectRatio = '16 / 9' }: Props) {
  const videoRef = useRef<HTMLVideoElement>(null)
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const packets = useRef<Packet[]>([])

  useEffect(() => {
    const video = videoRef.current!
    const canvas = canvasRef.current!
    const ctx = canvas.getContext('2d')!
    packets.current = []

    const hls = new Hls({ liveSyncDurationCount: 3, lowLatencyMode: false })
    let hlsRetry: number | undefined
    hls.on(Hls.Events.ERROR, (_, data) => {
      if (!data.fatal) return
      if (data.type === Hls.ErrorTypes.MEDIA_ERROR) {
        hls.recoverMediaError()
        return
      }
      // The playlist is 404 until the first segment is processed, so keep trying.
      clearTimeout(hlsRetry)
      hlsRetry = window.setTimeout(() => {
        hls.loadSource(hlsUrl(cameraId))
        hls.startLoad()
      }, 3000)
    })
    hls.loadSource(hlsUrl(cameraId))
    hls.attachMedia(video)

    let ws: WebSocket
    let wsRetry: number | undefined
    let attempt = 0
    let closed = false
    const connect = () => {
      ws = new WebSocket(overlayUrl(cameraId))
      ws.onopen = () => (attempt = 0)
      ws.onmessage = (e) => {
        const p = parsePacket(e.data)
        if (p) insertPacket(packets.current, p)
      }
      ws.onclose = () => {
        if (!closed) wsRetry = window.setTimeout(connect, backoffMs(attempt++))
      }
    }
    connect()

    let width = video.clientWidth
    let height = video.clientHeight
    const observer = new ResizeObserver(() => {
      width = video.clientWidth
      height = video.clientHeight
    })
    observer.observe(video)

    let frame = 0
    const render = () => {
      frame = requestAnimationFrame(render)
      const dpr = window.devicePixelRatio || 1
      const w = Math.round(width * dpr)
      const h = Math.round(height * dpr)
      if (canvas.width !== w || canvas.height !== h) {
        canvas.width = w
        canvas.height = h
      }
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      ctx.clearRect(0, 0, width, height)
      const now = hls.playingDate
      if (!now || !video.videoWidth) return
      const p = findPacket(packets.current, now.getTime(), fps)
      if (p) draw(ctx, p.msg, contentArea(width, height, video.videoWidth, video.videoHeight))
    }
    render()

    return () => {
      closed = true
      cancelAnimationFrame(frame)
      observer.disconnect()
      clearTimeout(hlsRetry)
      clearTimeout(wsRetry)
      ws.close()
      hls.destroy()
    }
  }, [cameraId, fps])

  if (!Hls.isSupported()) return <p>This browser does not support hls.js playback.</p>

  return (
    <div className="relative w-full bg-black" style={{ aspectRatio }}>
      <video ref={videoRef} className="h-full w-full object-contain" muted autoPlay playsInline />
      <canvas ref={canvasRef} className="pointer-events-none absolute inset-0 h-full w-full" />
    </div>
  )
}

function draw(ctx: CanvasRenderingContext2D, msg: OverlayMsg, area: ReturnType<typeof contentArea>) {
  ctx.font = '12px sans-serif'
  ctx.textBaseline = 'top'
  ctx.lineWidth = 2
  for (const t of msg.tracks) {
    const color = t.alert === null ? 'lime' : 'red'
    const x = area.x + t.x1 * area.w
    const y = area.y + t.y1 * area.h
    ctx.strokeStyle = color
    ctx.strokeRect(x, y, (t.x2 - t.x1) * area.w, (t.y2 - t.y1) * area.h)
    const speed = t.speed_kmh === null ? '' : ` ${Math.round(t.speed_kmh)} km/h`
    text(ctx, `#${t.track_id} ${t.class_name}${speed}`, x, Math.max(0, y - 14), color)
  }
  Object.entries(msg.occupancy).forEach(([zone, n], i) => text(ctx, `${zone}: ${n}`, 4, 4 + i * 16, 'white'))
}

function text(ctx: CanvasRenderingContext2D, s: string, x: number, y: number, color: string) {
  ctx.fillStyle = 'rgba(0, 0, 0, 0.6)'
  ctx.fillRect(x, y, ctx.measureText(s).width + 4, 14)
  ctx.fillStyle = color
  ctx.fillText(s, x + 2, y + 1)
}
