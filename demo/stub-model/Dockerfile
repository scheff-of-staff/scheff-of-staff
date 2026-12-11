# syntax=docker/dockerfile:1
# The demo's stand-in model: a static binary on distroless, as nonroot.
# Standard library only, so there is nothing to download but the
# toolchain. No shell; the health check is the binary itself.

FROM golang:1.26.12-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/stub-model .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/stub-model /stub-model
EXPOSE 4000
USER nonroot:nonroot
ENTRYPOINT ["/stub-model"]
