# syntax=docker/dockerfile:1
# handbrake-batch — watched-folder HandBrakeCLI transcoder
#
# HandBrake is built from source because there is no official Linux CLI
# release tarball — only a Flatpak (which we do not use).
#
# Build with GPU support (VAAPI drivers for /dev/dri):
#   docker build --build-arg GPU=1 -t handbrake-batch:gpu .
# Otherwise CPU-only:
#   docker build -t handbrake-batch:cpu .
#
# HandBrake source ref (tag/branch/commit):
#   docker build --build-arg HANDBRAKE_REF=1.9.0 .

ARG HANDBRAKE_REF=master
ARG GPU=0

# --------------------------------------------------------------------
# Stage 1 — Go watcher builder
# --------------------------------------------------------------------

FROM golang:1.24-bookworm AS builder

WORKDIR /build

# Copy watcher source and build static binary.
COPY watcher/ ./
RUN go mod download \
    && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /watcher ./cmd/watcher

# --------------------------------------------------------------------
# Stage 2 — HandBrake build from source
# --------------------------------------------------------------------

FROM debian:bookworm-slim AS handbrake-build

ARG GPU
ARG HANDBRAKE_REF

# Install HandBrake build dependencies (per official HandBrake Debian docs:
# https://handbrake.fr/docs/en/latest/developer/install-dependencies-debian.html)
RUN apt-get update && apt-get install -y --no-install-recommends \
        autoconf \
        automake \
        build-essential \
        ca-certificates \
        cmake \
        curl \
        git \
        libass-dev \
        libbz2-dev \
        libfontconfig-dev \
        libfreetype-dev \
        libfribidi-dev \
        libharfbuzz-dev \
        libjansson-dev \
        liblzma-dev \
        libmp3lame-dev \
        libnuma-dev \
        libogg-dev \
        libopus-dev \
        libsamplerate0-dev \
        libspeex-dev \
        libssl-dev \
        libtheora-dev \
        libtool \
        libtool-bin \
        libturbojpeg0-dev \
        libvorbis-dev \
        libvpx-dev \
        libx11-dev \
        libx264-dev \
        libxml2-dev \
        m4 \
        make \
        meson \
        nasm \
        ninja-build \
        patch \
        pkg-config \
        zlib1g-dev \
    && rm -rf /var/lib/apt/lists/*

# VAAPI dependencies for GPU encoding (Intel/AMD /dev/dri).
# https://handbrake.fr/docs/en/latest/developer/build-linux.html (--enable-vaapi)
RUN if [ "$GPU" = "1" ]; then \
        apt-get update && apt-get install -y --no-install-recommends \
            libva-dev \
            libdrm-dev \
        && rm -rf /var/lib/apt/lists/*; \
    fi

# Clone HandBrake source and build the CLI only (--disable-gtk).
WORKDIR /handbrake
RUN git clone --depth 1 --branch "$HANDBRAKE_REF" https://github.com/HandBrake/HandBrake.git . \
    && CONFIGURE_ARGS="--launch-jobs=$(nproc) --launch --disable-gtk" \
    && if [ "$GPU" = "1" ]; then CONFIGURE_ARGS="$CONFIGURE_ARGS --enable-vaapi"; fi \
    && ./configure $CONFIGURE_ARGS \
    && test -x build/HandBrakeCLI

# --------------------------------------------------------------------
# Stage 3 — Runtime
# --------------------------------------------------------------------

FROM debian:bookworm-slim AS runtime

ARG GPU

# Runtime dependencies: ffmpeg (ffprobe), ca-certificates.
RUN apt-get update && apt-get install -y --no-install-recommends \
        ffmpeg \
        ca-certificates \
        libjansson4 \
        libturbojpeg0 \
        libbluray2 \
        libdvdnav4 \
    && rm -rf /var/lib/apt/lists/*

# VAAPI drivers for GPU encoding (Intel/AMD /dev/dri passthrough).
RUN if [ "$GPU" = "1" ]; then \
        apt-get update && apt-get install -y --no-install-recommends \
            intel-media-va-driver \
            i965-va-driver \
            mesa-va-drivers \
            mesa-vdpau-drivers \
        && rm -rf /var/lib/apt/lists/*; \
    fi

# Copy HandBrakeCLI binary from the build stage.
COPY --from=handbrake-build /handbrake/build/HandBrakeCLI /usr/local/bin/HandBrakeCLI
RUN chmod +x /usr/local/bin/HandBrakeCLI

# Copy the watcher binary. Probing, Selection, and encoding all run
# in-process; HandBrakeCLI is the only external tool invoked.
COPY --from=builder /watcher /usr/local/bin/watcher
RUN chmod +x /usr/local/bin/watcher

# The image's built-in default preset: the watcher's fallback when a
# deployment mounts no preset file (cmd/watcher's builtinPresetFile
# must match this path — main_test.go pins them together).
COPY default-preset.json /app/default-preset.json

# Verify HandBrakeCLI runs.
RUN HandBrakeCLI --version

# Orchestrator env only (ADR 0013): the mount topology and the
# config locator. Every behavioral knob's default lives in the
# watcher binary (and config.example.json shows the config.json
# surface) — declaring them here again would put a deprecated env
# form into every image deployment, and the v1.3.0 first soak showed
# exactly that: ten deprecation warnings noise-bombing every startup
# regardless of the operator's compose. The contract test
# TestDockerfileDeclaresNoDeprecatedEnv pins this line set.
ENV INPUT_DIR=/input \
    OUTPUT_DIR=/output \
    CONFIG_DIR=/config

VOLUME ["/input", "/output", "/config"]
WORKDIR /app

ENTRYPOINT ["/usr/local/bin/watcher"]
