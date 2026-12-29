FROM python:3.12-slim
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    gcc libc6-dev pkg-config libwebkit2gtk-4.1-dev xvfb xauth dbus-x11 fonts-noto-cjk git ca-certificates nodejs \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /src
