"""Per-camera state machine (spec §9.3.2-§9.3.6)."""
from prometheus_client import Counter, Gauge, Histogram

FRAMES = Counter("analytics_frames", "Frames processed", ["camera_id"])
FRAMES_DROPPED = Counter("analytics_frames_dropped", "Frames dropped", ["camera_id", "reason"])
RESETS = Counter("analytics_resets", "Processor resets", ["camera_id", "reason"])
PROCESS_SECONDS = Histogram("analytics_process_seconds", "Per-frame processing time")
DETECTION_LAG = Gauge("analytics_detection_lag_seconds", "now - frame timestamp", ["camera_id"])
ACTIVE_TRACKS = Gauge("analytics_active_tracks", "Confirmed tracks", ["camera_id"])
EVENTS = Counter("analytics_events", "Events emitted", ["camera_id", "event_type"])
PUBLISH_ERRORS = Counter("analytics_publish_errors", "Failed analytics publishes")


def window_start(ts: float) -> float:
    """floor(ts / 10) * 10, epoch seconds UTC."""
    raise NotImplementedError


class CameraProcessor:
    """Processes detections.<camera_id> messages in order.

    process() and flush() return the messages to publish, in publish order, as
    (subject, payload) with subject "overlay.<camera_id>" (§8.3) or
    "analytics.<camera_id>" (§8.4). The caller (main.py) does the publishing.
    """

    def __init__(self, camera_id: str):
        self.camera_id = camera_id

    def process(self, msg: dict) -> list[tuple[str, dict]]:
        raise NotImplementedError

    def flush(self) -> list[tuple[str, dict]]:
        """Close the open window (if it has frames) and return its message."""
        raise NotImplementedError
