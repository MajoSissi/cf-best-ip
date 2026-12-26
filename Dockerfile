# syntax=docker/dockerfile:1
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/cf-best-ip . && mkdir -p /out/data

FROM alpine:3.20
RUN apk add --no-cache ca-certificates su-exec tzdata \
	&& addgroup -g 65532 -S app \
	&& adduser -u 65532 -S -G app -h /data app
COPY --from=build /out/cf-best-ip /cf-best-ip
COPY --from=build /out/data /data
COPY docker-entrypoint.sh /docker-entrypoint.sh
RUN chmod +x /docker-entrypoint.sh && chown -R 65532:65532 /data
ENV CFBEST_DATA=/data WEB_PORT=17878
VOLUME ["/data"]
EXPOSE 17878
ENTRYPOINT ["/docker-entrypoint.sh"]
CMD ["/cf-best-ip"]
