FROM debian:13-slim
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends e2fsprogs libarchive13t64 zstd >/dev/null && rm -r /var/lib/apt/lists
