# jit-broker: holds the GitHub App key and hands each runner a single-use JIT config.
# Build from the repository root after `npm run build` (dist/ is committed).
FROM node:25-alpine
WORKDIR /app
ENV NODE_ENV=production
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts && npm cache clean --force
COPY dist ./dist
USER node
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
CMD ["node", "dist/cli.js", "runner", "broker"]
