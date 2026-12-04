// Coordinates are normalized 0..1 against the original camera frame (spec 6.1).

export type Point = [number, number]

/** cameras.roi_config (spec 6.6). */
export interface RoiConfig {
  lines: { id: string; start: Point; end: Point }[]
  zones: { id: string; polygon: Point[]; direction_deg: number | null }[]
  homography: { src: Point[]; dst_m: Point[] } | null
}

/** One item of GET /api/cameras (spec 9.2.2). */
export interface Camera {
  id: string
  name: string
  stream_url: string
  headers: Record<string, string> | null
  target_fps: number
  source_fps: number
  frame_width: number
  frame_height: number
  roi_config: RoiConfig | null
  is_active: boolean
  created_at: string
  updated_at: string
  status: 'running' | 'retrying' | 'stopped'
}

/** One confirmed track (spec 8.3). */
export interface Track {
  track_id: number
  x1: number
  y1: number
  x2: number
  y2: number
  conf: number
  class_name: string
  speed_kmh: number | null
  dwell_seconds: number | null
  alert: 'wrong_way' | 'stopped_vehicle' | null
}

/** overlay.<camera_id>, forwarded verbatim over /ws/overlay/<id> (spec 8.3). */
export interface OverlayMsg {
  camera_id: string
  frame_seq: number
  timestamp: string
  occupancy: Record<string, number>
  tracks: Track[]
}
