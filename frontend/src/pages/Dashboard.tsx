// Players and status for active cameras (spec 9.4.4). The alert panel is Tahap 5.
import { useEffect, useState } from 'react'
import HlsOverlayPlayer from '../components/HlsOverlayPlayer'
import { listCameras } from '../lib/api'
import type { Camera } from '../types/telemetry'

const POLL_MS = 10_000

export default function Dashboard() {
  const [cameras, setCameras] = useState<Camera[] | null>(null)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    const abort = new AbortController()
    let timer: number | undefined
    const poll = async () => {
      try {
        const list = await listCameras(abort.signal)
        setCameras(list)
        setError(null)
      } catch (e) {
        if (abort.signal.aborted) return
        setError(e instanceof Error ? e.message : String(e))
      }
      if (!abort.signal.aborted) timer = window.setTimeout(poll, POLL_MS)
    }
    poll()
    return () => {
      abort.abort()
      clearTimeout(timer)
    }
  }, [])

  return (
    <main className="p-4">
      <h1 className="mb-4 text-xl font-bold">Traffic Analytics</h1>
      {error && <p role="alert">Cannot load cameras: {error}</p>}
      {!cameras && !error && <p>Loading cameras...</p>}
      {cameras?.length === 0 && <p>No active cameras.</p>}
      <div className={`grid gap-4 ${cameras && cameras.length > 1 ? 'md:grid-cols-2' : ''}`}>
        {cameras?.map((c) => (
          <section key={c.id}>
            <h2>
              {c.name} <span>({c.status})</span>
            </h2>
            <HlsOverlayPlayer
              cameraId={c.id}
              fps={Math.min(c.target_fps, c.source_fps)}
              aspectRatio={`${c.frame_width} / ${c.frame_height}`}
            />
          </section>
        ))}
      </div>
    </main>
  )
}
