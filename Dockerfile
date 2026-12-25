# Klados server image — headless build, no CGO/Wails/GTK.
# The images are those of mise.toml's versions. Tag and digest move together:
# docker buildx imagetools inspect <image>:<tag>

# ---- Proto codegen (gen/ and frontend/src/gen/ are gitignored) ----
# buf.gen.yaml runs local plugins, which the image of buf does not have.
FROM golang:1.26.12-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS protoplugins
RUN go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12 && \
    go install connectrpc.com/connect/v2/cmd/protoc-gen-connect-go@v2.0.2

FROM bufbuild/buf:1.73.0@sha256:75d8f756f0919dcded71e67968a91adfe55fe4dd62c4900c57bbfcd7fe625608 AS buf

FROM node:25.8.1-alpine@sha256:5209bcaca9836eb3448b650396213dbe9d9a34d31840c2ae1f206cb2986a8543 AS protogen
RUN npm install -g @bufbuild/protoc-gen-es@2.17.0
COPY --from=buf /usr/local/bin/buf /usr/local/bin/
COPY --from=protoplugins /go/bin /usr/local/bin/
WORKDIR /src
COPY buf.yaml buf.gen.yaml ./
COPY proto proto
RUN buf generate

# ---- Frontend ----
FROM node:25.8.1-alpine@sha256:5209bcaca9836eb3448b650396213dbe9d9a34d31840c2ae1f206cb2986a8543 AS frontend
RUN npm install -g pnpm@10.33.0
WORKDIR /src
COPY pnpm-workspace.yaml pnpm-lock.yaml package.json ./
COPY patches patches
COPY frontend/package.json frontend/package.json
COPY packages packages
COPY apps/docs/package.json apps/docs/package.json
RUN pnpm install --frozen-lockfile
COPY frontend frontend
COPY schemas schemas
COPY --from=protogen /src/frontend/src/gen frontend/src/gen
RUN cd frontend && pnpm build

# ---- Backend ----
FROM golang:1.26.12-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS backend
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=protogen /src/gen gen
COPY --from=frontend /src/frontend/dist frontend/dist
COPY --from=frontend /src/frontend/third-party.json frontend/third-party.json
RUN go run ./build/notices klados-server
RUN CGO_ENABLED=0 go build -tags headless -trimpath -ldflags "-s -w" -o /klados .
RUN mkdir /data

# ---- Runtime ----
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=backend /klados /klados
COPY --from=backend /src/LICENSE /src/frontend/dist/third-party-notices.txt /licenses/
# All persistent state (imported kubeconfigs, config, session, plugins,
# schema cache) lives under /data — mount a PVC there. A new Docker volume takes
# its owner from here.
COPY --from=backend --chown=65532:65532 /data /data
ENV XDG_CONFIG_HOME=/data/config \
    XDG_STATE_HOME=/data/state \
    XDG_DATA_HOME=/data/data \
    XDG_CACHE_HOME=/data/cache \
    HOME=/data
EXPOSE 8080
ENTRYPOINT ["/klados", "serve", "--addr", ":8080"]
