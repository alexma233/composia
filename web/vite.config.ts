import { fileURLToPath } from "node:url";
import { cp } from "node:fs/promises";
import { dirname, join } from "node:path";
import { createRequire } from "node:module";
import { defineConfig, searchForWorkspaceRoot } from "vite";
import { sveltekit } from "@sveltejs/kit/vite";
import adapter from "@sveltejs/adapter-static";
import tailwindcss from "@tailwindcss/vite";

const codemirrorSingletons = [
  "@codemirror/state",
  "@codemirror/view",
  "@codemirror/language",
  "@lezer/common",
  "@lezer/highlight",
  "@lezer/lr",
];

const require = createRequire(import.meta.url);
const icons = join(
  dirname(dirname(require.resolve("vscode-material-icons"))),
  "generated/icons",
);
const iconURL = `/@fs${icons}`;
const proxy = {
  "/api/controller": {
    target: process.env.COMPOSIA_DEV_CONTROLLER_ADDR ?? "http://127.0.0.1:7001",
    ws: true,
  },
};

const staticAdapter = adapter({ fallback: "index.html" });

export default defineConfig({
  resolve: {
    alias: { $lib: fileURLToPath(new URL("./src/lib", import.meta.url)) },
    dedupe: codemirrorSingletons,
  },
  optimizeDeps: {
    exclude: [
      "codemirror",
      "@codemirror/commands",
      "@codemirror/language-data",
      "@codemirror/lint",
      ...codemirrorSingletons,
    ],
  },
  server: {
    proxy,
    fs: { allow: [searchForWorkspaceRoot(process.cwd()), icons] },
  },
  preview: { proxy },
  plugins: [
    tailwindcss(),
    {
      name: "material-icons",
      configureServer(server) {
        server.middlewares.use(
          "/material-icons",
          (request, _response, next) => {
            request.url = `${iconURL}${request.url}`;
            next();
          },
        );
      },
    },
    sveltekit({
      adapter: {
        ...staticAdapter,
        async adapt(builder) {
          await staticAdapter.adapt(builder);
          await cp(icons, "build/material-icons", { recursive: true });
          await builder.compress("build");
        },
      },
    }),
  ],
});
