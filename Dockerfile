# Build the dashboard and the server, then ship them with the tools the server runs.
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
COPY internal/api/openapi.yaml /src/internal/api/
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS server
ARG TARGETOS TARGETARCH COMMIT COMMIT_DATE
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X github.com/sraakdock/sraakdock/internal/config.Commit=$COMMIT -X github.com/sraakdock/sraakdock/internal/config.CommitDate=$COMMIT_DATE" -o /sraakdock ./cmd/sraakdock

FROM alpine:3.23
# The update check reads these from the published image.
ARG COMMIT COMMIT_DATE
LABEL org.opencontainers.image.source=https://github.com/sraakdock/sraakdock \
      org.opencontainers.image.revision=$COMMIT \
      org.opencontainers.image.created=$COMMIT_DATE
RUN apk add --no-cache ca-certificates docker-cli docker-cli-buildx git openssh-client pgbouncer postgresql-client redis
COPY --from=server /sraakdock /usr/local/bin/sraakdock
ENTRYPOINT ["sraakdock"]
CMD ["serve"]
