"""Coordinate helpers (spec §6.1, §6.5, §9.3.4)."""
import math

import cv2
import numpy as np


def bottom_center(x1: float, y1: float, x2: float, y2: float) -> tuple[float, float]:
    """((x1+x2)/2, y2) in original-frame pixels."""
    return ((x1 + x2) / 2.0, y2)


def heading_deg(dx: float, dy: float) -> float:
    """(degrees(atan2(dy, dx)) + 360) % 360; 0=right, 90=down. Range [0, 360)."""
    return (math.degrees(math.atan2(dy, dx)) + 360.0) % 360.0


def deviation_deg(heading: float, direction: float) -> float:
    """min(|h-d|, 360-|h-d|), range 0..180."""
    d = abs(heading - direction) % 360.0
    return min(d, 360.0 - d)


def position_at(history: list[tuple[float, tuple[float, float]]], t: float, delta: float) -> tuple[float, float] | None:
    """Position of the history entry (timestamp, point) closest to t-delta, if within 0.5*delta; else None."""
    if not history:
        return None
    target = t - delta
    ts, point = min(history, key=lambda e: abs(e[0] - target))
    if abs(ts - target) <= 0.5 * delta:
        return point
    return None


def homography_matrix(src: list[list[float]], dst_m: list[list[float]], frame_w: int, frame_h: int) -> np.ndarray:
    """cv2.getPerspectiveTransform(src*[W,H], dst_m) as float32 inputs."""
    src_px = (np.asarray(src, dtype=np.float32) * [frame_w, frame_h]).astype(np.float32)
    return cv2.getPerspectiveTransform(src_px, np.asarray(dst_m, dtype=np.float32))


def project(m: np.ndarray, point: tuple[float, float]) -> tuple[float, float]:
    """Project one pixel point to road-plane metres with cv2.perspectiveTransform."""
    pts = np.asarray([[point]], dtype=np.float32)
    x, y = cv2.perspectiveTransform(pts, m)[0, 0]
    return (float(x), float(y))
