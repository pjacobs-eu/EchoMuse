// Tests for emosButtonState() in dashboard.jsx — what the emOS panel's Update
// button does for a device.
//
//     node controller/tests/emos_button.test.mjs
//
// A slot-update board (doebrite) updates its boot slots over the network only
// when em-slot is on the image and a build reference is on /data. The
// controller decides that (emosUpdateBlockedReason); the button must be
// disabled and carry the reason, never offer an update that would refuse.

import { readFileSync } from "fs";
import { fileURLToPath } from "url";
import { dirname, join } from "path";

const HERE = dirname(fileURLToPath(import.meta.url));
const src = readFileSync(join(HERE, "..", "static", "dashboard.jsx"), "utf8");

function liftFunction(name) {
  const start = src.indexOf(`function ${name}(`);
  if (start < 0) throw new Error(`dashboard.jsx no longer defines ${name}()`);
  let depth = 0;
  for (let i = src.indexOf("{", start); i < src.length; i++) {
    if (src[i] === "{") depth++;
    else if (src[i] === "}" && --depth === 0) return src.slice(start, i + 1);
  }
  throw new Error(`could not find the end of ${name}`);
}

const { emosButtonState } = await import(
  "data:text/javascript;base64," + Buffer.from(
    liftFunction("emosButtonState") + "\nexport { emosButtonState };"
  ).toString("base64"));

let failures = 0;
function check(name, got, want) {
  const g = JSON.stringify(got), w = JSON.stringify(want);
  if (g === w) return;
  failures++;
  console.error(`FAIL: ${name}\n      got ${g}, want ${w}`);
}

// A connected device with an update and nothing blocking it: the button works.
check("available and connected is enabled",
  emosButtonState({ connected: true, emosUpdateAvailable: true }, {}),
  { busy: false, blocked: null, avail: true, disabled: false });

// No update available: disabled, but not blocked.
check("no update is disabled, not blocked",
  emosButtonState({ connected: true, emosUpdateAvailable: false }, {}),
  { busy: false, blocked: null, avail: false, disabled: true });

// Disconnected: disabled, though an update does exist (avail is about the
// release, not the link).
check("disconnected is disabled",
  emosButtonState({ connected: false, emosUpdateAvailable: true }, {}),
  { busy: false, blocked: null, avail: true, disabled: true });

// A slot-update board the controller says cannot update yet: blocked wins over
// availability — never offer an update that would refuse — and the reason rides.
const REASON = "this Echo has no emOS build reference on it yet";
check("blocked overrides an available update",
  emosButtonState({ connected: true, emosUpdateAvailable: true,
                    emosUpdateBlockedReason: REASON }, {}),
  { busy: false, blocked: REASON, avail: false, disabled: true });

// Blocked while disconnected: still blocked, still disabled.
check("blocked and disconnected",
  emosButtonState({ connected: false, emosUpdateBlockedReason: REASON }, {}),
  { busy: false, blocked: REASON, avail: false, disabled: true });

// An update already running: busy and disabled.
check("in progress is busy and disabled",
  emosButtonState({ connected: true, emosUpdateAvailable: true,
                    emos_update_in_progress: true }, {}),
  { busy: true, blocked: null, avail: true, disabled: true });

// Queued behind another update: busy and disabled.
check("queued is busy and disabled",
  emosButtonState({ connected: true, emosUpdateAvailable: true,
                    emos_update_queued: true }, {}),
  { busy: true, blocked: null, avail: true, disabled: true });

// Another transfer in flight on this device (pushing): disabled.
check("pushing is disabled",
  emosButtonState({ connected: true, emosUpdateAvailable: true }, { pushing: true }),
  { busy: false, blocked: null, avail: true, disabled: true });

// The local-build (emosBusy) path: busy and disabled.
check("a local build in flight is busy",
  emosButtonState({ connected: true, emosUpdateAvailable: true }, { emosBusy: true }),
  { busy: true, blocked: null, avail: true, disabled: true });

if (failures) {
  console.error(`\n${failures} failure(s)`);
  process.exit(1);
}
console.log("emos_button: all checks passed");
