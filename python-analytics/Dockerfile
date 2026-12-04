# Deliberate deviation from tech-specs.md §3/§9.3.9 (human decision): distroless runtime for image size.
# Debian 13 (trixie) everywhere, so copied binaries and libraries match the runtime glibc.
FROM ghcr.io/astral-sh/uv:0.13.12@sha256:9a080616fc96583cc7014041433121eec66b0e00d255a25b4d9ba81397716fbb AS uv

FROM python:3.12.16-slim-trixie@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016 AS build
RUN apt-get update && apt-get install -y --no-install-recommends libgl1 libglib2.0-0 libxcb1 && rm -rf /var/lib/apt/lists/*
COPY --from=uv /uv /usr/local/bin/uv
WORKDIR /app
COPY pyproject.toml uv.lock ./
RUN UV_PYTHON_DOWNLOADS=never UV_LINK_MODE=copy uv sync --frozen --no-dev --no-install-project --no-cache
# Assemble the Python runtime without packaging tools, headers, test suites or GUI modules.
RUN set -eu; \
    mkdir -p /rt/usr/local/bin /rt/usr/local/lib /rt/usr/lib/x86_64-linux-gnu; \
    cp -a /usr/local/bin/python /usr/local/bin/python3 /usr/local/bin/python3.12 /rt/usr/local/bin/; \
    cp -a /usr/local/lib/libpython3* /usr/local/lib/python3.12 /rt/usr/local/lib/; \
    cd /rt/usr/local/lib/python3.12; \
    rm -rf site-packages/* ensurepip idlelib tkinter turtledemo test config-3.12-* lib-dynload/_tkinter*; \
    find /rt -name __pycache__ -prune -exec rm -rf {} +
# Copy the shared libraries that the interpreter and wheels link against; glibc and the C++ runtime come from distroless/cc.
RUN find /usr/local/bin/python3.12 /rt/usr/local/lib /app/.venv -type f \( -name '*.so*' -o -name python3.12 \) -exec ldd {} + 2>/dev/null \
    | awk '$2 == "=>" && $3 ~ "^(/usr)?/lib/" { print $3 }' | sort -u \
    | grep -vE '/(libc|libm|libdl|libpthread|librt|libgcc_s|libstdc\+\+)\.so' \
    | xargs -I{} cp -L {} /rt/usr/lib/x86_64-linux-gnu/

FROM gcr.io/distroless/cc-debian13:nonroot@sha256:29ee70762214fe8190cea04ef1c0a84a8365879e047ce8f911ae5a5ab2355fa2
COPY --from=build /rt/ /
WORKDIR /app
COPY --from=build /app/.venv ./.venv
COPY src ./src
ENV PATH=/app/.venv/bin:/usr/local/bin:/usr/bin \
    LD_LIBRARY_PATH=/usr/local/lib \
    PYTHONPATH=/app/src \
    PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1
USER 65532:65532
CMD ["/app/.venv/bin/python", "-m", "analytics_worker.main"]
