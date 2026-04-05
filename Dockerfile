# ---- build stage ----------------------------------------------------------
# We pin the Go toolchain to the minimum version required by the assignment.
# The builder image also carries the C toolchain, which we don't need, hence
# CGO_ENABLED=0 and the switch to a distroless runtime below.
FROM golang:1.26-alpine AS builder
WORKDIR /src

# Dependencies are vendored into the repo, so no `go mod download` is needed.
# This makes builds hermetic and avoids pulling modules from the network inside
# the Docker build sandbox (which may not have DNS for proxy.golang.org).
COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build \
    -mod=vendor \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/app ./cmd/app

# ---- runtime stage --------------------------------------------------------
# distroless/static gives us a small image with no shell, no package manager,
# and no vulnerabilities inherited from a base distro.
#
# We use CMD (not ENTRYPOINT) so operators can override the command, e.g.
# `docker-compose run --rm app ./app` — which the assignment spells out
# explicitly. WORKDIR=/ means `./app` resolves to `/app`.
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /
COPY --from=builder /out/app /app
USER nonroot:nonroot
EXPOSE 50051 8080
CMD ["/app"]
