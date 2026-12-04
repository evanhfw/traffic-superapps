"""Pure behavior helpers (spec §9.3.3 step 3, §9.3.5)."""


def track_class(classes: list[int]) -> int:
    """Majority class of the last 10 entries; on a tie, the most recent of the tied classes."""
    raise NotImplementedError


def class_changes(classes: list[int]) -> int:
    """Number of i with classes[i] != classes[i-1] within the last 10 entries."""
    raise NotImplementedError


def speed_sample(dist_m: float, dt: float) -> float | None:
    """dist_m / dt * 3.6 km/h; None if dt < 0.5 or v > 200."""
    raise NotImplementedError


def median_speed(samples: list[float]) -> float | None:
    """Median of the last 5 samples; None if fewer than 3."""
    raise NotImplementedError


def congestion_spike(history: list[float], occupancy_avg: float) -> bool:
    """history = occupancy_avg of previous windows (oldest first); only the last 180 count,
    needs >= 90. True if occupancy_avg > mean + 2*std (population) and occupancy_avg >= 3."""
    raise NotImplementedError
