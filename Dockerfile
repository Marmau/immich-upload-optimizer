FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
ARG VERSION=local
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /immich-upload-optimizer .

# Upstream 1.0.2, reused for its prebuilt avifenc, ImageMagick and ffmpeg.
FROM ghcr.io/joojoooo/immich-upload-optimizer@sha256:c1c0c903281d1751eef16ea708a6541c19d82939ec4672f1f03164b5f70a1291
COPY --from=build /immich-upload-optimizer /usr/local/bin/immich-upload-optimizer
