FROM golang:1.27.1-bookworm@sha256:8d48e12ec56735e9358640898b9d9b9fcca110612ed8a5567438c0a1baa24e66 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY main.go ./
COPY internal/ internal/
COPY web/ web/
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -buildvcs=false -o /canteen .

FROM extenddb/extenddb-postgres:1.2.0@sha256:a3b62da67399377c0601c2b979443017cd5c7feae5f2a72d553a79042169505b
COPY --from=build /canteen /usr/local/bin/canteen
COPY --chmod=0555 scripts/deploy/start.sh /usr/local/bin/start-canteen
USER 10001:10001
ENV PORT=10000
EXPOSE 10000
# Render checks the app endpoint instead of the inherited database port.
HEALTHCHECK NONE
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/start-canteen"]
