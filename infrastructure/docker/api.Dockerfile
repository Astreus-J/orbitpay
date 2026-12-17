# syntax=docker/dockerfile:1
# Build context: the repository root.
#   docker build -f infrastructure/docker/api.Dockerfile -t orbitpay-api:dev .

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY apps ./apps
COPY services ./services
COPY adapters ./adapters
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/orbitpay-api ./apps/api

# distroless/static has no shell and no package manager: a smaller surface for a payments service.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/orbitpay-api /orbitpay-api
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/orbitpay-api"]
