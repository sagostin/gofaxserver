# Stage 1: Build the Go application
FROM golang:1.26-bookworm AS builder

# Configure Go proxy and set working directory
ENV GOPROXY=https://proxy.golang.org,direct
WORKDIR /app

# Copy source code (dependencies are vendored in vendor/, no go mod download needed)
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -mod=vendor -a -installsuffix cgo -o main ./gofaxserver/cmd/gofaxserver

# Stage 2: Final image using Debian Bookworm Slim
FROM debian:bookworm-slim

# Update package lists and install runtime & build dependencies in one RUN command.
# The lib*-dev packages are ImageMagick delegates: without them, ./configure
# silently disables TIFF/JPEG/PDF support and magick fails at runtime with
# "no decode delegate for this image format".
RUN apt-get update && apt-get install -y \
    ca-certificates \
    bash \
    ghostscript \
    curl \
    wget \
    autoconf \
    pkg-config \
    build-essential \
    nftables \
    ipset \
    libcap2-bin \
    libpng-dev \
    libtiff-dev \
    libjpeg-dev \
    libopenjp2-7-dev \
    libgs-dev \
    libfontconfig-dev \
    libfreetype6-dev \
    libbz2-dev \
    libxml2-dev \
    zlib1g-dev \
    liblcms2-dev \
    liblzma-dev \
    libwebp-dev \
    libgraphviz-dev && \
    rm -rf /var/lib/apt/lists/*

# Create a non-root user
RUN adduser --disabled-password --gecos "" appuser

# Download and build ImageMagick 7 from source (Debian 12 only packages
# version 6). No automated check covers this version: bump it by hand.
WORKDIR /tmp
RUN wget https://github.com/ImageMagick/ImageMagick/archive/refs/tags/7.1.2-39.tar.gz && \
    tar xzf 7.1.2-39.tar.gz && \
    cd ImageMagick-7.1.2-39 && \
    ./configure --prefix=/usr/local --with-bzlib=yes --with-fontconfig=yes --with-freetype=yes --with-gslib=yes --with-gvc=yes --with-jpeg=yes --with-jp2=yes --with-png=yes --with-tiff=yes --with-xml=yes --with-gs-font-dir=/usr/share/fonts --disable-static && \
    make -j$(nproc) && \
    make install && \
    ldconfig /usr/local/lib && \
    cd / && rm -rf /tmp/ImageMagick-7.1.2-39*

# Fail the image build if the TIFF/PDF delegates were not picked up — better
# to break the build than to ship a container that can't convert faxes.
RUN magick -list format | grep -qE '^ *TIFF.*rw' && \
    magick -list format | grep -qE '^ *PDF.*rw'

# Set working directory and copy the pre-built Go binary from the builder stage
WORKDIR /app
COPY --from=builder /app/main .

# Shared fax temp dir (faxing.temp_dir). FreeSWITCH must see the same files
# at the same path (store-and-forward), so this is a mount point in the
# compose files. Pre-create it owned by appuser so a fresh named volume
# inherits the right ownership.
RUN mkdir -p /var/lib/gofaxserver/tmp && chown -R appuser:appuser /var/lib/gofaxserver

# IP sentry (security.enabled): the firewall binaries need CAP_NET_ADMIN as a
# file capability so the non-root appuser can program host netfilter rules —
# the container must ALSO be started with `cap_add: NET_ADMIN` (host
# networking means the container shares the host's network namespace).
RUN setcap cap_net_admin+ep /usr/sbin/nft && setcap cap_net_admin+ep /usr/sbin/ipset

# Switch to non-root user
USER appuser

# Expose ports as needed
EXPOSE 8022
EXPOSE 8080

# Command to run the application
CMD ["./main"]