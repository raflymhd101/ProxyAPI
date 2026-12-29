FROM --platform=$BUILDPLATFORM golang:1.26-bookworm AS builder

WORKDIR /app

COPY go.mod go.sum ./

RUN go mod download

COPY . .

ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown
ARG TARGETOS
ARG TARGETARCH

# Cross-compile on the build host so multi-arch images need no emulated Go build.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -buildvcs=false -ldflags="-s -w -X 'main.Version=${VERSION}' -X 'main.Commit=${COMMIT}' -X 'main.BuildDate=${BUILD_DATE}'" -o /out/proxyapi ./cmd/server/

FROM alpine:3

RUN apk add --no-cache tzdata ca-certificates

WORKDIR /proxyapi

COPY --from=builder /out/proxyapi /proxyapi/proxyapi

COPY config.example.yaml /proxyapi/config.example.yaml

EXPOSE 8317

ENV TZ=Asia/Jakarta

CMD ["./proxyapi"]
