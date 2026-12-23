FROM golang:1.27.5-trixie@sha256:0927a69e8e51ee2a7c8a9eebd81faf0dc9b363f3192a7e84f8c9b41635565f3c AS build
ARG GOPROXY
ENV GOPROXY=${GOPROXY}
WORKDIR /src
COPY . .
# Drop the go.work entries whose module is not in the build context, such as
# the private berth: a module of go.work that requires another one by version
# makes Go fetch that version's go.mod, which needs access to its repository.
RUN go work edit $(awk '$1 ~ /^[.][/]/ { print $1 }' go.work | while read -r dir; do [ -f "$dir/go.mod" ] || printf ' -dropuse=%s' "$dir"; done)
WORKDIR /src/mast
RUN CGO_ENABLED=0 go build -trimpath -o /out/mast ./cmd/mast

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /out/mast /usr/local/bin/mast
USER 65532:65532
ENTRYPOINT ["mast"]
CMD ["-config", "/etc/mast/mast.toml"]
