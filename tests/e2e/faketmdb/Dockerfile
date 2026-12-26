FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY main.go .
RUN CGO_ENABLED=0 go mod init faketmdb >/dev/null 2>&1 && CGO_ENABLED=0 go build -o /faketmdb .

FROM scratch
COPY --from=build /faketmdb /faketmdb
EXPOSE 8080
ENTRYPOINT ["/faketmdb"]
