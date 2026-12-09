// Report Pi's own context-window occupancy to a local herdr instance.
//
// Pi computes occupancy in-process (it estimates the projected branch and
// knows the model's window), so a saved session file cannot answer how full
// the window is. herdr's pane metadata is the channel it already provides for
// this kind of reading, and roost reads it back by pane id.
//
// Install beside herdr's own Pi integration:
//   cp roost-context.js ~/.pi/agent/extensions/roost-context.js
// It does nothing unless it runs inside herdr.
import { createHash } from "node:crypto";
import { createConnection } from "node:net";

export default function (pi) {
  const env = process.env;
  if (env.HERDR_ENV !== "1" || !env.HERDR_SOCKET_PATH || !env.HERDR_PANE_ID) return;
  const endpoint = process.platform === "win32" ? `\\\\.\\pipe\\${env.HERDR_SOCKET_PATH}` : env.HERDR_SOCKET_PATH;
  let sequence = Date.now() * 1000;
  let queue = Promise.resolve();

  function report(ctx, clear) {
    // RPC and print modes are headless: there is no pane to describe.
    if (!ctx || ctx.mode !== "tui") return queue;
    let file;
    try {
      const found = ctx.sessionManager?.getSessionFile?.();
      file = typeof found === "string" && found.startsWith("/") ? found : undefined;
    } catch {
      file = undefined;
    }
    const usage = clear ? undefined : ctx.getContextUsage?.();
    const tokens = {
      // The file is the identity: /new and /resume reuse one terminal, and a
      // stale report must not describe the next conversation.
      roost_pi_session: clear || !file ? null : createHash("sha256").update(file).digest("hex"),
      roost_pi_used: usage?.tokens == null ? null : String(usage.tokens),
      roost_pi_size: usage?.contextWindow ? String(usage.contextWindow) : null,
      roost_pi_model: (!clear && ctx.model?.id) || null,
      roost_pi_provider: (!clear && ctx.model?.provider) || null,
      // The thinking depth pi is running at ("off" … "max"). A saved session
      // records it per response, but a pane that has not answered yet has no
      // response to read, and the composer's metadata line is exactly the place
      // a person checks before asking.
      roost_pi_effort: clear ? null : (ctx.thinkingLevel ?? null),
    };
    sequence = Math.max(sequence + 1, Date.now() * 1000);
    const body = JSON.stringify({
      id: "roost:pi-context",
      method: "pane.report_metadata",
      params: { pane_id: env.HERDR_PANE_ID, source: "custom:roost-pi", agent: "pi", tokens, seq: sequence },
    }) + "\n";
    queue = queue.then(() => new Promise((resolve) => {
      const socket = createConnection(endpoint, () => socket.write(body));
      socket.setTimeout(500, () => socket.destroy());
      socket.on("data", () => socket.destroy());
      socket.on("error", () => socket.destroy());
      socket.on("close", resolve);
    }));
    return queue;
  }

  // A turn changes occupancy; compaction and /tree replace it; a model switch
  // replaces the window it is measured against.
  for (const event of ["session_start", "model_select", "turn_end", "agent_settled", "session_compact", "session_tree"]) {
    pi.on(event, (_event, ctx) => report(ctx, false));
  }
  pi.on("session_shutdown", (_event, ctx) => report(ctx, true));
}
