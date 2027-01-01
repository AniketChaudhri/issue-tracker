# Multi-stage build: compile in a Go image, ship only the binaries in a small
# Alpine image. One image holds all four commands; Compose picks which to run.
FROM golang:1.27-alpine AS build
WORKDIR /src
# Download modules first so this layer is cached until go.mod/go.sum change.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/ ./cmd/...

FROM alpine:3.22
RUN adduser -D -u 10001 app
COPY --from=build /out/ /app/
USER app
ARG VERSION=dev
ENV APP_VERSION=$VERSION
EXPOSE 8080
CMD ["/app/api"]
