"""Coordinate helpers (spec §6.1, §6.5, §9.3.4)."""
import numpy as np


def bottom_center(x1: float, y1: float, x2: float, y2: float) -> tuple[float, float]:
    """((x1+x2)/2, y2) in original-frame pixels."""
    raise NotImplementedError


def heading_deg(dx: float, dy: float) -> float:
    """(degrees(atan2(dy, dx)) + 360) % 360; 0=right, 90=down. Range [0, 360)."""
    raise NotImplementedError


def deviation_deg(heading: float, direction: float) -> float:
    """min(|h-d|, 360-|h-d|), range 0..180."""
    raise NotImplementedError


def position_at(history: list[tuple[float, tuple[float, float]]], t: float, delta: float) -> tuple[float, float] | None:
    """Position of the history entry (timestamp, point) closest to t-delta, if within 0.5*delta; else None."""
    raise NotImplementedError


def homography_matrix(src: list[list[float]], dst_m: list[list[float]], frame_w: int, frame_h: int) -> np.ndarray:
    """cv2.getPerspectiveTransform(src*[W,H], dst_m) as float32 inputs."""
    raise NotImplementedError


def project(m: np.ndarray, point: tuple[float, float]) -> tuple[float, float]:
    """Project one pixel point to road-plane metres with cv2.perspectiveTransform."""
    raise NotImplementedError
