# Build stage
FROM node:20-alpine AS builder

# Install pnpm
RUN npm install -g pnpm

# Set working directory
WORKDIR /app

# Copy package files
COPY package.json pnpm-lock.yaml ./

# Install dependencies
RUN pnpm install --frozen-lockfile --config.strict-dep-builds=false

# Copy source code
COPY . .

# Build the application
RUN pnpm build

# Signaling build stage — servidor Go de sinalização WebRTC (screenshare)
FROM golang:1.27-alpine AS signer
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY signaling/go.mod signaling/go.sum ./
RUN go mod download
COPY signaling/*.go ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags='-s -w' -o /out/signaling .

# Production stage
FROM nginx:alpine

# Copy built application from builder stage
COPY --from=builder /app/dist /usr/share/nginx/html

# Copy signaling binary (estático, funciona no musl do alpine)
COPY --from=signer /out/signaling /usr/local/bin/signaling

# Copy custom nginx configuration
COPY nginx.conf /etc/nginx/conf.d/default.conf

# Entrypoint: signaling em background + nginx como PID 1
COPY docker-entrypoint.sh /docker-entrypoint.sh
RUN chmod +x /docker-entrypoint.sh

# Persistência do cadastro de chaves/admin (keys.json). Monte um volume aqui
# no CasaOS — sem ele, tudo se perde ao recriar o container.
VOLUME ["/data"]

# Expose port 80
EXPOSE 80

# Start signaling + nginx
CMD ["/docker-entrypoint.sh"]