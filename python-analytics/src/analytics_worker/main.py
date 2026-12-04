"""NATS loop, publishes processor output (spec §9.3.1, §9.3.7)."""
import asyncio
import json
import logging
import os
import signal
import time

import nats
from prometheus_client import start_http_server

from .processor import PUBLISH_ERRORS, CameraProcessor

log = logging.getLogger("analytics")

IDLE_SECONDS = 300.0
IDLE_CHECK_SECONDS = 30.0


def encode(payload: dict) -> bytes:
    return json.dumps(payload, separators=(",", ":")).encode()


async def publish(nc, js, messages: list[tuple[str, dict]]) -> None:
    for subject, payload in messages:
        data = encode(payload)
        if subject.startswith("overlay."):
            await nc.publish(subject, data)
            continue
        for attempt in range(4):
            try:
                await js.publish(subject, data, timeout=5)
                break
            except Exception:
                if attempt == 3:
                    PUBLISH_ERRORS.inc()
                    log.exception("analytics publish failed", extra={"subject": subject})
                else:
                    await asyncio.sleep(2**attempt)


async def run() -> None:
    url = os.environ["NATS_URL"]
    start_http_server(int(os.environ.get("METRICS_PORT", "9100")))
    nc = await nats.connect(url, max_reconnect_attempts=-1)
    js = nc.jetstream()

    processors: dict[str, CameraProcessor] = {}
    last_seen: dict[str, float] = {}
    sub = await nc.subscribe("detections.>")
    stop = asyncio.Event()

    def request_stop() -> None:
        stop.set()

    loop = asyncio.get_running_loop()
    for sig in (signal.SIGTERM, signal.SIGINT):
        loop.add_signal_handler(sig, request_stop)

    async def consume() -> None:
        async for msg in sub.messages:
            try:
                detection = json.loads(msg.data)
                camera_id = detection["camera_id"]
            except Exception:
                log.exception("bad detections message")
                continue
            last_seen[camera_id] = time.monotonic()
            processor = processors.get(camera_id)
            if processor is None:
                processor = processors[camera_id] = CameraProcessor(camera_id)
            try:
                await publish(nc, js, processor.process(detection))
            except Exception:
                log.exception("frame processing failed", extra={"camera_id": camera_id})

    async def reap_idle() -> None:
        while not stop.is_set():
            await asyncio.sleep(IDLE_CHECK_SECONDS)
            now = time.monotonic()
            for camera_id in [c for c, t in last_seen.items() if now - t > IDLE_SECONDS]:
                log.info("removing idle processor", extra={"camera_id": camera_id})
                await publish(nc, js, processors.pop(camera_id).flush())
                del last_seen[camera_id]

    consumer = asyncio.create_task(consume())
    reaper = asyncio.create_task(reap_idle())
    await stop.wait()
    if consumer.done() and not consumer.cancelled() and consumer.exception() is not None:
        log.error("consumer stopped: %s", consumer.exception())

    consumer.cancel()
    reaper.cancel()
    for processor in processors.values():
        await publish(nc, js, processor.flush())
    await nc.drain()


def main() -> None:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s %(message)s")
    asyncio.run(run())


if __name__ == "__main__":
    main()
