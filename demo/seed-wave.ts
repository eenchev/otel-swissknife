import { LINKED_AT_S, linked, waveLoads, WAVE_STEP_S } from "./src/seed";
const BASE = "http://127.0.0.1:8080";
const end = Date.now() + Number(process.argv[2] || 400) * 1000;
const post = (spec: object) => fetch(BASE + "/api/v1/loads", { method: "POST", body: JSON.stringify(spec) });
const t0 = Date.now();
for (let step = 0; Date.now() < end; step++) {
  for (const spec of waveLoads(step, Date.now())) await post(spec);
  await new Promise((r) => setTimeout(r, Math.max(0, t0 + (step * WAVE_STEP_S + LINKED_AT_S) * 1000 - Date.now())));
  for (const spec of linked(Date.now())) await post(spec);
  await new Promise((r) => setTimeout(r, Math.max(0, t0 + (step + 1) * WAVE_STEP_S * 1000 - Date.now())));
}
