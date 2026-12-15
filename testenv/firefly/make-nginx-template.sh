#!/bin/sh
# The Firefly III image listens on IPv6 too, which fails on Docker hosts
# without IPv6. This writes the image's own nginx template minus that line.
cd "$(dirname "$0")"
docker run --rm --entrypoint cat fireflyiii/core:latest /etc/nginx/site-opts.d/http.conf.template |
  grep -v 'listen \[::\]' > http.conf.template
