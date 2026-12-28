FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie AS build

WORKDIR /app

COPY go.mod go.sum* ./
RUN go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH
ARG VERSION="dev"
ARG GO_LDFLAGS="-s -w -X main.version=${VERSION}"

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
  -trimpath \
  -ldflags="${GO_LDFLAGS}" \
  -o /usr/local/bin/stampy \
  .

###############################################################################

FROM scratch

COPY --from=build /usr/local/bin/stampy /usr/local/bin/stampy

ENTRYPOINT ["/usr/local/bin/stampy"]
