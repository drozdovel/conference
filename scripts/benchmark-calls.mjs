import { execFile, spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import { setTimeout as sleep } from "node:timers/promises";
import { promisify } from "node:util";

const exec = promisify(execFile);
const scenarios = {
  "30": { rooms: 1, senders: 15, viewers: 15, video: true },
  "10x5": { rooms: 10, senders: 3, viewers: 2, video: true },
  audio: { rooms: 1, senders: 5, viewers: 0, video: false },
  video: { rooms: 1, senders: 2, viewers: 0, video: true },
};
const scenarioName = process.argv[2];
const scenario = scenarios[scenarioName];
if (!scenario) throw new Error("Choose 30, 10x5, audio, or video");
const { LIVEKIT_URL, LIVEKIT_CLI = "livekit-cli", CALLS_BENCH_SECONDS = "35", CALLS_BENCH_TRACK_EGRESS_FILE,
  CALLS_BENCH_CONTAINERS = "teachers-calls-local-livekit-1,teachers-calls-local-egress-1" } = process.env;
if (!LIVEKIT_URL || !["127.0.0.1", "localhost", "[::1]"].includes(new URL(LIVEKIT_URL).hostname)) {
  throw new Error("Set LIVEKIT_URL to the isolated local LiveKit instance");
}
const capture = scenarioName === "audio" || scenarioName === "video";
if (capture && !CALLS_BENCH_TRACK_EGRESS_FILE) throw new Error("Set CALLS_BENCH_TRACK_EGRESS_FILE to a local LiveKit AutoTrackEgress configuration");
const containers = CALLS_BENCH_CONTAINERS.split(",");

async function sample(phase) {
  const { stdout } = await exec("docker", ["stats", "--no-stream", "--format", "{{json .}}", ...containers]);
  for (const line of stdout.trim().split("\n")) {
    const data = JSON.parse(line);
    process.stdout.write(`${JSON.stringify({ phase, at: new Date().toISOString(), container: data.Name,
      cpu: data.CPUPerc, memory: data.MemUsage, network: data.NetIO })}\n`);
  }
}

const ids = Array.from({ length: scenario.rooms }, () => `load:${randomUUID()}`);
const children = [];
try {
  for (let i = 0; i < 3; i++) await sample("baseline");
  await Promise.all(ids.map((id) => exec(LIVEKIT_CLI, ["create-room", "--name", id, "--empty-timeout", "120",
    ...(capture ? ["--track-egress-file", CALLS_BENCH_TRACK_EGRESS_FILE] : [])])));
  const runs = ids.map((id) => new Promise((resolve, reject) => {
    const child = spawn(LIVEKIT_CLI, ["load-test", "--room", id, "--duration", `${CALLS_BENCH_SECONDS}s`,
      "--audio-publishers", String(scenario.senders), "--video-publishers", String(scenario.video ? scenario.senders : 0),
      "--video-resolution", "medium", "--video-codec", "vp8", "--subscribers", String(scenario.viewers),
      "--layout", "3x3", "--num-per-second", "15"], { stdio: ["ignore", "ignore", "pipe"] });
    children.push(child);
    child.stderr.pipe(process.stderr, { end: false });
    child.once("error", reject);
    child.once("close", (code) => code === 0 ? resolve() : reject(new Error(`LiveKit CLI exited ${code}`)));
  }));
  const complete = Promise.all(runs);
  const duration = Number(CALLS_BENCH_SECONDS);
  const start = Date.now();
  const sampling = (async () => {
    while (Date.now() - start < (duration - 1) * 1000) {
      await sample(Date.now() - start < 7000 ? "ramp" : "active");
      if (Date.now() - start < (duration - 1) * 1000) await sleep(900);
    }
  })();
  await Promise.all([complete, sampling]);
  process.stdout.write(`${JSON.stringify({ scenario: scenarioName, ids, ...scenario, duration })}\n`);
} finally {
  for (const child of children) if (child.exitCode === null) child.kill();
  await Promise.allSettled(ids.map((id) => exec(LIVEKIT_CLI, ["delete-room", "--room", id])));
}
