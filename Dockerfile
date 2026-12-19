FROM golang:1.27-alpine AS builder
LABEL maintainer="davrot@uni-bremen.de"

WORKDIR /src
# Copy the module files first so module downloads stay cached
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Build to a dedicated path so the final image can carry the binary only
RUN CGO_ENABLED=0 go build -o /out/acme-dns .

FROM alpine:latest

WORKDIR /root/
# Only the compiled binary ships in the production image - no source,
# tests or module cache (upstream acme-dns#384)
COPY --from=builder /out/acme-dns ./acme-dns
RUN mkdir -p /etc/acme-dns
RUN mkdir -p /var/lib/acme-dns
RUN apk --no-cache add ca-certificates && update-ca-certificates

VOLUME ["/etc/acme-dns", "/var/lib/acme-dns"]
ENTRYPOINT ["./acme-dns"]
EXPOSE 53 80 443
EXPOSE 53/udp
