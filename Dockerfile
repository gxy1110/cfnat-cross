# 多阶段构建：最终镜像只包含静态二进制。
FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=docker" -o /out/cfnat .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata && adduser -D -H -u 10001 cfnat
COPY --from=build /out/cfnat /usr/local/bin/cfnat
RUN mkdir -p /data && chown -R cfnat:cfnat /data
USER cfnat
WORKDIR /data
VOLUME ["/data"]
EXPOSE 8080 1234
ENTRYPOINT ["cfnat", "run", "-data-dir", "/data"]
