# ---- Stage 1: build ---------------------------------------------------------
FROM node:22-alpine AS builder

WORKDIR /build

# Dependency layer first for cache efficiency.
COPY package.json package-lock.json ./
RUN npm install --ignore-scripts

COPY tsconfig.json ./
COPY src/ ./src/

RUN npm run build

# Prune devDependencies so the production image carries only what it runs.
# --ignore-scripts prevents postinstall hooks from running in the build context.
RUN npm install --omit=dev --ignore-scripts

# ---- Stage 2: run -----------------------------------------------------------
FROM node:22-alpine

# Running as the built-in `node` user rather than root.
USER node

WORKDIR /app

# Copy only the production node_modules and the compiled output.
COPY --from=builder --chown=node:node /build/node_modules ./node_modules
COPY --from=builder --chown=node:node /build/dist ./dist
COPY --from=builder --chown=node:node /build/package.json ./

EXPOSE 3000

# The public key is mounted at runtime, not baked in. Even though it is public,
# baking it into the image would couple the image to a specific key pair and
# make rotation require a rebuild.
ENV NODE_ENV=production

CMD ["node", "dist/server.js"]