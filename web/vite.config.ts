import { fileURLToPath } from "node:url";
import { defineConfig } from "vite";
import { sveltekit } from "@sveltejs/kit/vite";
import adapter from "@sveltejs/adapter-node";
import tailwindcss from "@tailwindcss/vite";

const codemirrorSingletons = [
  "@codemirror/state",
  "@codemirror/view",
  "@codemirror/language",
  "@lezer/common",
  "@lezer/highlight",
  "@lezer/lr",
];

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
  plugins: [tailwindcss(), sveltekit({ adapter: adapter() })],
});
