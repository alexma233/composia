// The adapter defaults to 512 KiB, but workspace file uploads have no global size cap.
if (!Deno.env.has("BODY_SIZE_LIMIT"))
  Deno.env.set("BODY_SIZE_LIMIT", "Infinity");
await import("./build/index.js");
