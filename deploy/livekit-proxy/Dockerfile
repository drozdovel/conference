# TLS reverse proxy for the LiveKit SFU signaling endpoint.
#
# Deployed as its own CapRover app (`livekit`) so CapRover terminates HTTPS for
# livekit.ailab.im. Caddy forwards to the livekit-server container, which runs
# in the `conference-livekit` docker-compose stack on the same overlay network.
# Caddy's reverse_proxy upgrades WebSockets transparently — LiveKit signaling
# needs no extra configuration.
FROM caddy:2-alpine
COPY Caddyfile /etc/caddy/Caddyfile
