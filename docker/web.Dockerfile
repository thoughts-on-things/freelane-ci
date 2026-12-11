# freelane-web: the dashboard. Serves the built app on port 3000 and passes its API calls and
# sign-in to the control plane, so the browser talks to one origin.
FROM node:24-alpine AS build
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web ./
RUN npm run build

# The server uses only Node's standard library, so the image carries no node_modules.
FROM node:24-alpine
WORKDIR /web
COPY --from=build /web/dist ./dist
COPY web/server/main.ts web/server/proxy.ts ./server/
USER node
EXPOSE 3000
ENTRYPOINT ["node", "server/main.ts"]
