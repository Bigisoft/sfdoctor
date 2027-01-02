# The test machine: Go, the rpm that writes packages the phone reads, a bus and the phone's shell tools.
FROM golang:1.27-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends \
    rpm systemd systemd-sysv dbus dbus-daemon libglib2.0-bin busybox python3 file procps \
    && rm -rf /var/lib/apt/lists/*
