# syntax=docker/dockerfile:1.29@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183
FROM --platform=$BUILDPLATFORM denoland/deno:2.9.8@sha256:a0d88a7fcbd44f062cba2748e19df67d30290ad12aa203c7c1e0b12462c483f0 AS deps

WORKDIR /src

COPY deno.json deno.lock package.json ./
COPY web/package.json ./web/package.json

RUN --mount=type=cache,id=composia-web-deno-deps-v2,target=/deno-dir,sharing=locked \
    deno install --frozen

FROM deps AS builder

COPY web ./web

RUN deno task web:build

FROM denoland/deno:2.9.8@sha256:a0d88a7fcbd44f062cba2748e19df67d30290ad12aa203c7c1e0b12462c483f0 AS prod-deps

WORKDIR /app

COPY deno.json deno.lock package.json ./
COPY web/package.json ./web/package.json

RUN --mount=type=cache,id=composia-web-deno-prod-v2,target=/deno-dir,sharing=locked \
    deno install --frozen --prod

FROM denoland/deno:distroless-2.9.8@sha256:88882a0c54683c0953cdc26684e02111aa93c1f66e8c489900281ae4a3f5c8ad AS final

WORKDIR /app

ENV NODE_ENV=production \
    HOST=0.0.0.0 \
    PORT=3000

COPY --from=prod-deps /app/package.json ./package.json
COPY --from=prod-deps /app/node_modules ./node_modules
COPY --from=prod-deps /app/web/package.json ./web/package.json
COPY --from=prod-deps /app/web/node_modules ./web/node_modules
COPY --from=builder /src/web/build ./web/build
COPY --from=builder /src/web/server.mjs ./web/server.mjs

WORKDIR /app/web

EXPOSE 3000

USER 65532:65532

CMD ["run", "--allow-env", "--allow-net", "--allow-read=/app", "--no-prompt", "server.mjs"]
