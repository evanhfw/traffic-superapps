"""Pure behavior helpers (spec §9.3.3 step 3, §9.3.5)."""
from collections import Counter

import numpy as np


def track_class(classes: list[int]) -> int:
    """Majority class of the last 10 entries; on a tie, the most recent of the tied classes."""
    recent = classes[-10:]
    counts = Counter(recent)
    top = max(counts.values())
    for cls in reversed(recent):
        if counts[cls] == top:
            return cls
    raise AssertionError("unreachable: non-empty classes")


def class_changes(classes: list[int]) -> int:
    """Number of i with classes[i] != classes[i-1] within the last 10 entries."""
    recent = classes[-10:]
    return sum(1 for a, b in zip(recent, recent[1:]) if a != b)


def speed_sample(dist_m: float, dt: float) -> float | None:
    """dist_m / dt * 3.6 km/h; None if dt < 0.5 or v > 200."""
    if dt < 0.5:
        return None
    v = dist_m / dt * 3.6
    return None if v > 200 else v


def median_speed(samples: list[float]) -> float | None:
    """Median of the last 5 samples; None if fewer than 3."""
    recent = samples[-5:]
    if len(recent) < 3:
        return None
    return float(np.median(recent))


def congestion_spike(history: list[float], occupancy_avg: float) -> bool:
    """history = occupancy_avg of previous windows (oldest first); only the last 180 count,
    needs >= 90. True if occupancy_avg > mean + 2*std (population) and occupancy_avg >= 3."""
    recent = history[-180:]
    if len(recent) < 90:
        return False
    if occupancy_avg < 3:
        return False
    arr = np.asarray(recent, dtype=np.float64)
    return bool(occupancy_avg > arr.mean() + 2.0 * np.std(arr, ddof=0))
