FROM node:26-alpine AS web
WORKDIR /src/web
RUN npm install -g pnpm@12
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /lm-ground .

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=build /lm-ground /usr/local/bin/lm-ground
ENV LMG_DATA=/data LMG_ADDR=:8600
VOLUME /data
EXPOSE 8600
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["lm-ground", "health"]
ENTRYPOINT ["lm-ground"]
