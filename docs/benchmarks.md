# Benchmarks

## TensorRT engine, `trtexec --loadEngine` (§12 Tahap 0, V3)

2026-12-04. GTX 1660 SUPER, Windows driver 621.40 (WSL2), image `nvcr.io/nvidia/tritonserver:26.04-py3`, `yolo26s` FP16.

| batch | mean ms | median ms | p95 ms | p99 ms | batches/s | frames/s |
|---|---|---|---|---|---|---|
| 1 | 5.92962 | 5.55469 | 8.83289 | 9.8848 | 171.505 | 172 |
| 2 | 8.71684 | 8.6568 | 9.04834 | 9.47302 | 117.521 | 235 |
| 4 | 16.1866 | 16.0999 | 16.8613 | 17.421 | 63.189 | 253 |

Batch 4 is below the 60 ms limit of §12.
