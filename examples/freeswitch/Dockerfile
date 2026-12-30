# FreeSWITCH for gofaxserver — SIP / T.38 termination (mod_sofia + mod_spandsp).
#
# Built from source at pinned commits: no SignalWire token is needed.
#
#   docker compose -f docker-compose.full.yml build freeswitch
#   # or, by hand (from the repo root):
#   docker build -f examples/freeswitch/Dockerfile -t gofaxserver-freeswitch:latest .
#
# A copy of the example configuration tree (examples/freeswitch/, seeded into
# volumes/freeswitch by `make fs-config`) is bind-mounted over /etc/freeswitch
# by docker-compose.full.yml at runtime — it is NOT baked in, so editing
# vars.xml / sofia.conf.xml only needs a container restart.
#
# Nothing here updates itself. The "CVE check" GitHub Action reports known
# vulnerabilities in the commits pinned below; pin release tags only, so it can
# match them to a version.

# --- patched libspandsp4 ---------------------------------------------------
# Every spandsp 3.1.x renders the fax page header at double width, which pushes
# the station ID and page number off the page (freeswitch/spandsp#129, open).
# FreeSWITCH 1.11.2+ requires spandsp 3.1.x, so build it with the fix instead
# of holding FreeSWITCH back. build-deb.sh fails if the header is truncated.
FROM debian:bookworm-slim AS spandsp
RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates git build-essential debhelper dh-autoreconf \
        autotools-dev doxygen docbook-xsl xsltproc libtiff-dev libjpeg-dev
COPY packaging/spandsp/ /src/
RUN /src/build-deb.sh /out

# --- FreeSWITCH + sofia-sip ------------------------------------------------
FROM debian:bookworm-slim AS build
SHELL ["/bin/bash", "-euo", "pipefail", "-c"]
RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates git build-essential autoconf automake libtool \
        libtool-bin pkg-config bison yasm \
        libcurl4-openssl-dev libedit-dev libjpeg-dev libminiupnpc-dev \
        libnatpmp-dev libncurses-dev libpcre2-dev libspeex-dev \
        libspeexdsp-dev libsqlite3-dev libsrtp2-dev libssl-dev libtiff-dev \
        uuid-dev zlib1g-dev
COPY --from=spandsp /out/ /tmp/spandsp/
RUN apt-get install -y --no-install-recommends /tmp/spandsp/*.deb

# Debian 12's own sofia-sip is older than the 1.13.20 FreeSWITCH requires.
ARG SOFIA_COMMIT=32d723dd1877f00ac8fa119b2544a97c460593e2
RUN git init -q /src/sofia-sip && cd /src/sofia-sip && \
    git fetch -q --depth 1 https://github.com/freeswitch/sofia-sip "$SOFIA_COMMIT" && \
    git checkout -q FETCH_HEAD && \
    eval "$(dpkg-buildflags --export=sh)" && \
    ./bootstrap.sh && \
    ./configure --prefix=/usr --with-glib=no --without-doxygen --disable-static && \
    make -j"$(nproc)" && \
    make install && make install DESTDIR=/out && ldconfig

# v1.11.5. Do not go below 1.11.4: older releases have a remotely triggerable
# T.38 memory corruption (CVE-2026-116783), an SDP a=crypto overflow
# (CVE-2026-115928) and the SIP MESSAGE RCE (CVE-2026-116779).
ARG FS_COMMIT=4bd5e8085484b876ef69813d75bc73bbebf660cb
RUN git init -q /src/freeswitch && cd /src/freeswitch && \
    git fetch -q --depth 1 https://github.com/signalwire/freeswitch "$FS_COMMIT" && \
    git checkout -q FETCH_HEAD && \
    printf '%s\n' \
        applications/mod_commands applications/mod_db applications/mod_dptools \
        applications/mod_spandsp endpoints/mod_sofia \
        event_handlers/mod_event_socket formats/mod_tone_stream \
        loggers/mod_logfile loggers/mod_syslog > modules.conf && \
    eval "$(dpkg-buildflags --export=sh)" && \
    ./bootstrap.sh -j && \
    ./configure --enable-portable-binary --disable-dependency-tracking \
        --prefix=/usr --localstatedir=/var --sysconfdir=/etc && \
    make -j"$(nproc)" && \
    make install DESTDIR=/out && \
    rm -rf /out/etc/freeswitch /out/usr/include /out/usr/lib/pkgconfig \
        /out/usr/share/freeswitch/htdocs /out/var/run /out/run && \
    find /out \( -name '*.la' -o -name '*.a' \) -delete && \
    find /out -type f \( -name '*.so*' -o -path '*/bin/*' \) \
        -exec sh -c 'strip --strip-unneeded "$1" 2>/dev/null || true' _ {} \;

# --- runtime ---------------------------------------------------------------
FROM debian:bookworm-slim
COPY --from=build /out/ /
RUN --mount=type=bind,from=spandsp,source=/out,target=/tmp/spandsp \
    apt-get update && \
    apt-get install -y --no-install-recommends \
        ca-certificates libcurl4 libedit2 libjpeg62-turbo libminiupnpc17 \
        libnatpmp1 libncurses6 libpcre2-8-0 libspeex1 libspeexdsp1 \
        libsqlite3-0 libsrtp2-1 libssl3 libtiff6 libuuid1 zlib1g \
        /tmp/spandsp/libspandsp4_*.deb && \
    apt-mark hold libspandsp4 && \
    ldconfig && \
    mkdir -p /etc/freeswitch /var/lib/freeswitch/db /var/log/freeswitch && \
    # Fail the build on the wrong spandsp or any missing library. \
    dpkg-query -W -f='${Version}\n' libspandsp4 | grep -q gofax && \
    mods=$(dirname "$(find /usr/lib -name mod_spandsp.so)") && \
    ldd "$mods/mod_spandsp.so" | grep -q 'libspandsp\.so\.4 => /' && \
    ! ldd /usr/bin/freeswitch /usr/bin/fs_cli "$mods"/*.so | grep 'not found' && \
    freeswitch -version && \
    rm -rf /var/lib/apt/lists/*

# Persistent state: /var/lib/freeswitch holds mod_db (sofia registrations and
# gofaxserver's softmodem-fallback flags) — mount it as a volume.
# /var/log/freeswitch holds freeswitch.log / sip traces.
VOLUME ["/var/lib/freeswitch", "/var/log/freeswitch"]

# Runs in the foreground as root (stock Debian behaviour). Root reads the
# 0640 gateway XML files gofaxserver writes into /etc/freeswitch/gateways
# without any extra permission plumbing.
CMD ["/usr/bin/freeswitch", "-nonat", "-nc", "-nf"]
