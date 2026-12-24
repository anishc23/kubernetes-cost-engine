FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY test/live ./test/live
RUN CGO_ENABLED=0 go build -trimpath -o /live ./test/live

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /live /live
ENTRYPOINT ["/live"]
