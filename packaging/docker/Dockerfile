# Muncher's container image (ghcr.io/pro-it-services/muncher), built by the
# release workflow from the release downloads, so it holds exactly what they
# hold: Muncher and its FFmpeg build.
#
#   docker buildx build -f packaging/docker/Dockerfile --platform linux/amd64,linux/arm64 .
#
# needs dist/muncher-linux-amd64.tar.xz and dist/muncher-linux-arm64.tar.xz
# (scripts/package.sh). See packaging/docker/README.md for running it.

# debian:trixie-slim, pinned by digest (update it with the base image's releases).
ARG BASE=debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

FROM ${BASE} AS unpack
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends xz-utils && rm -rf /var/lib/apt/lists/*
COPY dist/muncher-linux-${TARGETARCH}.tar.xz /tmp/muncher.tar.xz
RUN mkdir /out && tar -xJf /tmp/muncher.tar.xz -C /out --strip-components=1

FROM ${BASE}
# ca-certificates: TMDb and the other providers are reached over HTTPS.
# tzdata: schedules and the activity log in the server's time zone (TZ=...).
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates tzdata \
 && rm -rf /var/lib/apt/lists/*
COPY --from=unpack /out /usr/lib/muncher
RUN ln -s /usr/lib/muncher/muncher /usr/bin/muncher \
 && useradd --system --uid 1000 --user-group --home-dir /config --shell /usr/sbin/nologin muncher \
 && mkdir -p /config /media && chown muncher:muncher /config

# /config: database, settings, artwork cache, logs. Mount media under /media.
ENV MUNCHER_DATA_DIR=/config \
    MUNCHER_LISTEN=:8585 \
    NVIDIA_DRIVER_CAPABILITIES=compute,video,utility
VOLUME ["/config"]
EXPOSE 8585 8096
USER muncher
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
  CMD ["muncher", "health"]
ENTRYPOINT ["/usr/lib/muncher/muncher", "serve"]

LABEL org.opencontainers.image.title="Muncher" \
      org.opencontainers.image.description="Media server for movies, shows, music, books and photos" \
      org.opencontainers.image.source="https://github.com/Pro-IT-Services/muncher" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later AND GPL-3.0-or-later"
