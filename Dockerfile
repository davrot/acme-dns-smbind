FROM golang:1.27-alpine AS builder
LABEL maintainer="davrot@uni-bremen.de"

WORKDIR /tmp/acme-dns-smbind
# Copy the module files first so module downloads stay cached
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build

FROM alpine:latest

WORKDIR /root/
COPY --from=builder /tmp/acme-dns-smbind .
RUN mkdir -p /etc/acme-dns
RUN mkdir -p /var/lib/acme-dns
RUN rm -rf ./config.cfg
RUN apk --no-cache add ca-certificates && update-ca-certificates

VOLUME ["/etc/acme-dns", "/var/lib/acme-dns"]
ENTRYPOINT ["./acme-dns"]
EXPOSE 53 80 443
EXPOSE 53/udp
