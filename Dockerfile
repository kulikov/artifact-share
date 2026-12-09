FROM golang:1.27-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=dev
ARG GIT_COMMIT=unknown
ARG BUILD_DATE=unknown
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION} -X main.gitCommit=${GIT_COMMIT} -X main.buildDate=${BUILD_DATE}" -o /out/artifact-share ./cmd/artifact-share

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/artifact-share /artifact-share
EXPOSE 8080
ENTRYPOINT ["/artifact-share"]
