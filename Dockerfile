FROM golang:1.27-alpine AS build
ARG GOPROXY
ENV GOPROXY=${GOPROXY}
WORKDIR /src
COPY . .
WORKDIR /src/mast
RUN CGO_ENABLED=0 go build -trimpath -o /out/mast ./cmd/mast

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /out/mast /usr/local/bin/mast
USER 65532:65532
ENTRYPOINT ["mast"]
CMD ["-config", "/etc/mast/mast.toml"]
