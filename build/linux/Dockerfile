# Build image for the Linux binaries (Wails needs CGO, GTK 3 and WebKitGTK, so it cannot be cross-compiled from macOS).
# Used by scripts/build_linux.sh; the source tree is mounted, nothing is copied into the image.
# BASE is a per-architecture tag made by build_linux.sh (the classic Docker builder ignores --platform).
ARG BASE=golang:1.27-bookworm
FROM ${BASE}
RUN apt-get update && apt-get install -y --no-install-recommends \
        build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev ca-certificates \
    && rm -rf /var/lib/apt/lists/*
ENV GOTOOLCHAIN=auto GOFLAGS=-buildvcs=false
RUN go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1
WORKDIR /src
