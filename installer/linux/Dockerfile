# Builds ClipSync for Ubuntu (amd64). Ubuntu 22.04 as the base means the
# binary needs glibc 2.35, so it runs on Ubuntu 22.04, 24.04 and later.
FROM ubuntu:22.04
ARG GO_VERSION=1.27.3
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates curl gcc libc6-dev pkg-config \
        libgl1-mesa-dev libx11-dev libxcursor-dev libxrandr-dev libxinerama-dev libxi-dev libxxf86vm-dev \
        libwayland-dev libxkbcommon-dev wayland-protocols \
        dpkg-dev xvfb xclip \
    && rm -rf /var/lib/apt/lists/*
RUN curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz" | tar -C /usr/local -xz
ENV PATH=/usr/local/go/bin:/root/go/bin:$PATH CGO_ENABLED=1
