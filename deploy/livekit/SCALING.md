# Scaling recordings

## Topology — M1 + M2 over WireGuard

Recording moved from a real-time room render to **per-track capture on M1 +
offline ffmpeg render on M2**. The two boxes split the load:

| Host | Role |
|---|---|
| **M1** — `146.185.235.152`, 8 vCPU / 8 GB | CapRover + Postgres + Redis + meet API + LiveKit SFU + LiveKit egress (per-track captures only) |
| **M2** — `146.185.235.222`, 8 vCPU / 8 GB | A second LiveKit egress (per-track captures only) + the `meet --worker` render process: claims composite jobs from `composite_jobs`, runs ffmpeg, writes one composite MP4 to S3, and runs transcription |

Wired together by a private WireGuard tunnel on `10.13.13.0/24` (see
`deploy/wireguard/README.md`). M2 reaches M1's Postgres (`10.13.13.1:5432`),
Redis (`10.13.13.1:6379`) and LiveKit signaling (`10.13.13.1:7880`) over the
tunnel — none of those ports is exposed publicly.

## Why this split scales

A live room-composite egress is a headless-Chrome render: ~4 cores per
meeting, for the meeting's whole duration. 10 meetings = 40 cores. Doesn't
fit on the box.

The new pipeline:

1. **During the call**, each published track is captured by LiveKit egress:
   cameras and screen-shares are normalized to H.264 MP4 by TrackComposite
   egress, while microphones are captured directly as Opus/OGG for
   transcription. A typical 2-person call with screen share is 3 video egress
   jobs plus 2 audio jobs, spread across the egress instances on M1 and M2
   through the shared Redis queue.
2. **After the call**, a render job goes into the `composite_jobs` table.
   The worker on M2 claims jobs one at a time, runs ffmpeg (~3 CPU per
   render, capped via `FFMPEG_THREADS`), writes the composite MP4, deletes
   the raw captures. **No pressure on the call side; bursts of recordings
   queue up and the worker grinds through them.**

So the answer to "10 meetings simultaneously" is:

- **Live calls** are SFU work — M1 handles 10 rooms on ~3-4 cores.
- **Captures** are split across both egress instances — neither is a
  bottleneck below ~30 concurrent track jobs.
- **Renders** are batched on M2. If meetings end faster than the worker
  renders them, the queue grows and recordings appear with a delay —
  never lost.

## Sizing rules of thumb

| Component | CPU / instance | Memory | Where |
|---|---|---|---|
| LiveKit SFU (10 rooms) | ~3-4 | ~2 GB | M1 |
| LiveKit per-track egress | ~1 CPU per video + ~0.2 per audio | ~2 GB | M1 + M2 |
| meet API + Postgres + Redis | ~1.5 | ~3 GB | M1 |
| meet-worker (render) | 6 (one ffmpeg at a time, `FFMPEG_THREADS=6`) | ~3 GB | M2 |
| OS + buffer | ~1 | ~1 GB | both |

Both boxes at 8 vCPU / 8 GB fit this budget with room. The worker on M2 is
the obvious upgrade target: if recordings queue up faster than they render,
either bump M2 to more cores or add a second worker box on the same WG
mesh (M3 = `10.13.13.3`) — both will pull from the shared queue.

## How to deploy

### M1 — meet app (CapRover)

`make` builds the same image used in production. CapRover redeploys via
`/captain-definition`. Push to `main`, then trigger a deploy from the
CapRover dashboard (or via the CLI).

### M1 — service exposure to WG

Postgres, Redis and LiveKit signaling need to be reachable from M2. They
already run on M1 inside Docker overlay networks; expose each on M1's
WG IP only (never on the public interface):

```yaml
# Postgres (CapRover one-click)
# Add Port Mapping in the CapRover dashboard: 10.13.13.1:5432:5432
# Redis: 10.13.13.1:6379:6379
# LiveKit (deploy/livekit/docker-compose.yml): publish 7880
ports:
  - "10.13.13.1:7880:7880"
```

### M2 — recording stack

On a fresh M2:

```sh
# 1. install docker + compose (if not already)
curl -fsSL https://get.docker.com | sh

# 2. clone the repo (read-only — M2 doesn't push, only runs)
git clone <repo> /opt/conference && cd /opt/conference/deploy/recording

# 3. .env with M1 secrets — REDIS_PASSWORD, LIVEKIT_API_*, S3_*, etc.
cp .env.example .env
$EDITOR .env

# 4. build the meet image (or pull from your registry)
docker build -t meet:local -f ../Dockerfile ../..

# 5. up
docker compose up -d
docker compose logs -f
```

The egress on M2 will register itself with the SFU on M1 over the WG
tunnel and start receiving track-egress dispatches alongside M1's egress.
The worker will claim composite jobs from `composite_jobs`.

### Retiring the live composite

Once the offline path is trusted in production, flip the toggle on M1:

```sh
RECORDING_LIVE_COMPOSITE_ENABLED=false
```

…via the CapRover environment editor for the `meet` app, then redeploy.
Then prune the old single-egress block in `deploy/livekit/docker-compose.yml`
on M1 — it isn't needed once nothing dispatches room-composite jobs anymore.

### One render at a time — keep ffmpeg off M1

The composite + transcription + summary worker loops run in every process
that has a `RunWorker` goroutine, and they pull from the same
`composite_jobs` / `transcripts` rows via `FOR UPDATE SKIP LOCKED`. With
both M1 (the API process) and M2 (the dedicated worker box) spawning the
loops, two ffmpeg renders can run concurrently — one per box. M1 has no
memory headroom for that (SFU + Postgres + Redis + meet API already use
most of its 8 GB), so an ffmpeg run there competes with the call path.

To make M2 the only renderer, set on M1 via CapRover env editor:

```sh
RECORDING_INPROCESS_WORKERS_ENABLED=false
```

…then redeploy `meet`. M1 still receives webhooks and enqueues jobs; M2
processes them one at a time. Leaves the single-box default (M1 alone)
untouched — the toggle exists for the split deployment.
