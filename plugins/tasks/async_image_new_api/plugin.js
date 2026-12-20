export const meta = {
  apiVersion: 1,
  key: "async_image_new_api",
  name: "New API async image",
  version: "1.0.0",
  author: { name: "6789AI" },
  models: ["new-api-async-image"],
  fetchMode: "per_task",
};

export function buildSubmitRequest(ctx) {
  const body = { ...ctx.requestBody, model: ctx.upstreamModel, ["async"]: true };
  delete body.stream;
  return { url: ctx.submitUrl, method: "POST", body };
}

export function parseSubmitResponse(ctx, response) {
  return { taskId: String(response.body.task_id || response.body.id || "").trim(), taskData: response.body };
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
    case "in_progress":
      return { status: "IN_PROGRESS" };
    case "completed":
      return { status: body.data?.some((image) => image.url?.trim()) ? "SUCCESS" : "FAILURE" };
    case "failed":
      return { status: "FAILURE" };
    default:
      throw new Error("unknown New API image status");
  }
}
