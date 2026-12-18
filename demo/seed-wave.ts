import { waveLoads, WAVE_STEP_S } from "./src/seed";
const BASE = "http://127.0.0.1:8080";
const end = Date.now() + Number(process.argv[2] || 400) * 1000;
for (let step = 0; Date.now() < end; step++) {
  for (const spec of waveLoads(step)) await fetch(BASE + "/api/v1/loads", { method: "POST", body: JSON.stringify(spec) });
  await new Promise((r) => setTimeout(r, WAVE_STEP_S * 1000));
}
