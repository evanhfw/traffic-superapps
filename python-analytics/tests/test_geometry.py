"""Spec §6.5 and §9.3.4."""
import numpy as np
import pytest

from analytics_worker.geometry import (bottom_center, deviation_deg, heading_deg, homography_matrix,
                                       position_at, project)


@pytest.mark.parametrize("dx,dy,want", [
    (1, 0, 0), (0, 1, 90), (-1, 0, 180), (0, -1, 270),
    (1, 1, 45), (-1, 1, 135), (-1, -1, 225), (1, -1, 315),
])
def test_heading_deg(dx, dy, want):
    assert heading_deg(dx, dy) == pytest.approx(want)


def test_heading_deg_range():
    h = heading_deg(1, -1e-12)
    assert 0 <= h < 360


@pytest.mark.parametrize("heading,direction,want", [
    (0, 0, 0), (10, 350, 20), (350, 10, 20), (0, 180, 180), (90, 270, 180),
    (4.2, 180, 175.8), (359, 1, 2), (270, 90, 180), (100, 90, 10),
])
def test_deviation_deg(heading, direction, want):
    assert deviation_deg(heading, direction) == pytest.approx(want)


def test_bottom_center():
    assert bottom_center(100, 50, 200, 150) == pytest.approx((150, 150))


HIST = [(10.0 + k * 0.125, (float(k), 0.0)) for k in range(41)]  # t = 10.0 .. 15.0, x = k


@pytest.mark.parametrize("hist,t,delta,want", [
    (HIST, 15.0, 1.0, (32.0, 0.0)),      # target 14.0, exact entry
    (HIST, 15.0, 3.0, (16.0, 0.0)),      # target 12.0, exact entry
    (HIST, 15.06, 1.0, (32.0, 0.0)),     # target 14.06 -> nearest 14.0
    (HIST, 15.1, 1.0, (33.0, 0.0)),      # target 14.1 -> nearest 14.125
    (HIST, 10.9, 1.0, (0.0, 0.0)),       # target 9.9 -> 10.0, diff 0.1 <= 0.5
    ([(10.0, (7.0, 8.0))], 13.6, 3.0, (7.0, 8.0)),  # target 10.6, diff 0.6 <= 1.5
])
def test_position_at_available(hist, t, delta, want):
    assert position_at(hist, t, delta) == pytest.approx(want)


@pytest.mark.parametrize("hist,t,delta", [
    ([(10.0, (0.0, 0.0))], 14.6, 3.0),                       # target 11.6, diff 1.6 > 1.5
    ([(10.0, (0.0, 0.0))], 11.6, 1.0),                       # target 10.6, diff 0.6 > 0.5
    ([(10.0, (0.0, 0.0)), (11.0, (1.0, 1.0))], 12.0, 0.25),  # target 11.75, diff 0.75 > 0.125
    ([], 12.0, 1.0),
])
def test_position_at_unavailable(hist, t, delta):
    assert position_at(hist, t, delta) is None


def test_homography_scaling():
    # full frame -> 64 m x 36 m: 0.05 m per pixel on both axes
    m = homography_matrix([[0, 0], [1, 0], [1, 1], [0, 1]], [[0, 0], [64, 0], [64, 36], [0, 36]], 1280, 720)
    assert np.asarray(m).shape == (3, 3)
    assert project(m, (0.0, 0.0)) == pytest.approx((0.0, 0.0), abs=1e-4)
    assert project(m, (640.0, 360.0)) == pytest.approx((32.0, 18.0), abs=1e-4)
    assert project(m, (1280.0, 720.0)) == pytest.approx((64.0, 36.0), abs=1e-4)


def test_homography_point_order():
    # src[i] pairs with dst_m[i]: a trapezoid in the image maps to a 7 m x 30 m rectangle
    src = [[0.4, 0.5], [0.6, 0.5], [0.9, 1.0], [0.1, 1.0]]
    dst = [[0, 30], [7, 30], [7, 0], [0, 0]]
    m = homography_matrix(src, dst, 1280, 720)
    for (sx, sy), d in zip(src, dst):
        assert project(m, (sx * 1280, sy * 720)) == pytest.approx(tuple(d), abs=1e-3)
