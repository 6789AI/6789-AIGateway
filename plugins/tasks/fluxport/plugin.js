export const meta = {
  apiVersion: 1,
  key: "fluxport",
  name: "FluxPort",
  version: "1.0.0",
  author: { name: "6789AI" },
  models: ["midjourney-v8.2"],
  fetchMode: "per_task",
};

export function buildSubmitRequest(ctx) {
  const body = { ...ctx.requestBody, model: ctx.upstreamModel, n: 1 };
  if (body.model !== meta.models[0]) throw new Error("invalid Midjourney model");
  if (!body.parent_task_id) body.speed = "fast";
  return { url: ctx.submitUrl, method: "POST", body };
}

export function parseSubmitResponse(ctx, response) {
  return { taskId: response.body.task_id, taskData: response.body };
}

// The gateway resolves the trusted destination and applies the saved credentials.
// Honor its per-task snapshot even after a channel has been edited.
export function buildQueryRequest(ctx) {
  if (!ctx.queryUrl) throw new Error("missing polling URL");
  return { method: "GET", url: ctx.queryUrl };
}

export function parseTaskResult(ctx, body) {
  switch (String(body.status).trim().toLowerCase()) {
    case "queued":
      return { status: "QUEUED" };
    case "dispatching":
    case "running":
    case "paused":
    case "pending":
    case "uncertain":
      return { status: "IN_PROGRESS" };
    case "success":
      return { status: "SUCCESS" };
    case "failed":
    case "canceled":
    case "cancelled":
    case "client_disconnected":
      return { status: "FAILURE" };
    default:
      throw new Error("unknown Midjourney status");
  }
}
