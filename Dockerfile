FROM node:26.15.1-alpine3.24 AS ui-build
WORKDIR /src/ui
COPY ui/package.json ui/package-lock.json ./
RUN npm install --global npm@12.2.0 --no-audit --no-fund && npm ci
COPY ui/ ./
RUN npm run build

FROM golang:1.27.5-alpine3.24 AS go-build
WORKDIR /src
COPY go.mod go.sum ./
COPY third_party/go-smtp/go.mod ./third_party/go-smtp/go.mod
RUN go mod download
COPY . .
COPY --from=ui-build /src/ui/dist ./ui/dist
RUN CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags="-s -w" -o /out/knock .

FROM alpine:3.25
RUN apk add --no-cache ca-certificates \
    && mkdir -p /data/certs \
    && chown -R 10001:10001 /data
COPY --from=go-build /out/knock /usr/local/bin/knock
USER 10001:10001
EXPOSE 53/udp 53/tcp 80/tcp 443/tcp 8080/tcp 25/tcp 465/tcp 587/tcp 2525/tcp
ENTRYPOINT ["/usr/local/bin/knock"]
