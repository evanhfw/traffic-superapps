# syntax=docker/dockerfile:1.7
# Deliberate deviation from tech-specs.md §3 (debian:trixie-slim + apt ffmpeg) by human decision:
# distroless runtime with minimal static ffmpeg/ffprobe built from the same upstream version (7.1.5).

# Same distribution and compiler as the Debian ffmpeg package, so decoded output matches.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS ffmpeg
RUN apt-get update && apt-get install -y --no-install-recommends gcc libc6-dev make nasm xz-utils gnupg ca-certificates && rm -rf /var/lib/apt/lists/*
ADD --checksum=sha256:de668509caf9e35e3cd162473441fdb29538c6d96ed080292b3cf9e6fc5d558f https://ffmpeg.org/releases/ffmpeg-7.1.5.tar.xz /src/ffmpeg.tar.xz
ADD https://ffmpeg.org/releases/ffmpeg-7.1.5.tar.xz.asc /src/ffmpeg.tar.xz.asc
ADD https://ffmpeg.org/ffmpeg-devel.asc /src/ffmpeg-devel.asc
WORKDIR /src
# The signature must come from the FFmpeg release key, pinned by fingerprint.
RUN set -eu; export GNUPGHOME="$(mktemp -d)"; \
    gpg --batch -q --import ffmpeg-devel.asc; \
    gpg --batch --status-fd 1 --verify ffmpeg.tar.xz.asc ffmpeg.tar.xz \
      | grep -q '^\[GNUPG:\] VALIDSIG FCF986EA15E6E293A5644F10B4322F04D67658D8 '; \
    mkdir ffmpeg; tar -xf ffmpeg.tar.xz -C ffmpeg --strip-components=1
WORKDIR /src/ffmpeg
# Only what the commands in tech-specs.md §9.2.3 and §9.2.5 need: stdin/stdout, fMP4 and MPEG-TS,
# H.264/HEVC decoding, fps/scale/pad, rawvideo out. No network (§10: ffmpeg only reads stdin).
RUN ./configure --disable-everything --disable-autodetect --disable-network --disable-doc --disable-debug \
      --disable-avdevice --disable-postproc --disable-ffplay --disable-shared --enable-static \
      --pkg-config-flags=--static --extra-ldflags=-static \
      --enable-protocol=pipe \
      --enable-demuxer=mov,mpegts \
      --enable-parser=h264,hevc,aac \
      --enable-decoder=h264,hevc \
      --enable-bsf=extract_extradata \
      --enable-filter=fps,scale,pad,format \
      --enable-encoder=rawvideo \
      --enable-muxer=rawvideo \
    && make -j"$(nproc)" ffmpeg ffprobe \
    && strip ffmpeg ffprobe \
    && mkdir /out && cp ffmpeg ffprobe COPYING.LGPLv2.1 /out/

FROM golang:1.27-trixie@sha256:0265811751813d84b20ece57dc7af6c2f9832595c5e8dc3d138f05aca9f9bf28 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/server ./cmd/server

# Ships CA certificates and tzdata; no shell, no package manager.
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=ffmpeg /out/ffmpeg /out/ffprobe /usr/local/bin/
COPY --from=ffmpeg /out/COPYING.LGPLv2.1 /usr/share/doc/ffmpeg/
COPY --from=build /out/server /usr/local/bin/server
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/server"]
