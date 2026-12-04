"""Spec §9.3.3 step 3 (track class), §9.3.5 (speed, congestion, class_unstable), §9.3.6 (window)."""
import pytest

from analytics_worker.behaviors import class_changes, congestion_spike, median_speed, speed_sample, track_class
from analytics_worker.processor import window_start


@pytest.mark.parametrize("classes,want", [
    ([2], 2),
    ([2, 2, 7], 2),
    ([2, 7], 7),                         # tie -> most recent
    ([2, 7, 7, 2], 2),                   # tie -> most recent
    ([7] * 6 + [2] * 6 + [7] * 4, 2),    # only last 10 count: 6x car vs 4x truck
    ([3, 3, 3, 5, 5, 7, 7, 7], 7),       # 3 vs 7 tie (3 each) -> 7 is more recent
])
def test_track_class(classes, want):
    assert track_class(classes) == want


@pytest.mark.parametrize("classes,want", [
    ([2], 0),
    ([2, 7, 2, 7], 3),
    ([2, 2, 7, 7], 1),
    ([7] + [2] * 10, 0),                 # the 7->2 change is outside the last 10 entries
    ([7] + [2] * 9, 1),
    ([2, 7] * 10, 9),
])
def test_class_changes(classes, want):
    assert class_changes(classes) == want


@pytest.mark.parametrize("dist,dt,want", [
    (5.0, 1.0, 18.0),
    (2.5, 0.5, 18.0),       # dt exactly 0.5 accepted
    (5.0, 0.49, None),      # dt < 0.5
    (60.0, 1.0, None),      # 216 km/h > 200
    (55.0, 1.0, 198.0),
])
def test_speed_sample(dist, dt, want):
    got = speed_sample(dist, dt)
    assert got == (None if want is None else pytest.approx(want))


@pytest.mark.parametrize("samples,want", [
    ([], None),
    ([10.0, 20.0], None),
    ([10.0, 30.0, 20.0], 20.0),
    ([1.0, 2.0, 3.0, 4.0], 2.5),
    ([100.0, 100.0, 1.0, 2.0, 3.0, 4.0, 5.0], 3.0),   # last 5 only
])
def test_median_speed(samples, want):
    got = median_speed(samples)
    assert got == (None if want is None else pytest.approx(want))


@pytest.mark.parametrize("history,avg,want", [
    ([1.0] * 89, 10.0, False),          # inactive below 90 windows
    ([1.0] * 90, 3.0, True),            # mean 1, std 0
    ([1.0] * 90, 2.9, False),           # above mean+2std but < 3
    ([2.0, 4.0] * 50, 5.005, True),     # mean 3, population std 1 -> threshold 5.0
    ([2.0, 4.0] * 50, 4.99, False),
    ([100.0] * 20 + [1.0] * 180, 3.0, True),   # only the last 180 windows count
    ([1.0] * 90, 1.0, False),
])
def test_congestion_spike(history, avg, want):
    assert congestion_spike(history, avg) is want


@pytest.mark.parametrize("ts,want", [
    (1764834920.0, 1764834920.0),
    (1764834929.999, 1764834920.0),
    (1764834930.0, 1764834930.0),
    (1764834935.125, 1764834930.0),
])
def test_window_start(ts, want):
    assert window_start(ts) == want
