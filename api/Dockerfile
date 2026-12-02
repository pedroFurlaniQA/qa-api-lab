FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
RUN CGO_ENABLED=0 go build -o /device-cloud-mock .

FROM alpine:3.20
COPY --from=build /device-cloud-mock /device-cloud-mock
ENV HOST=0.0.0.0
EXPOSE 8080
HEALTHCHECK CMD wget -qO- http://localhost:8080/health || exit 1
ENTRYPOINT ["/device-cloud-mock"]
