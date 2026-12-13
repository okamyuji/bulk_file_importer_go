# syntax=docker/dockerfile:1
FROM node:22-alpine AS frontend
WORKDIR /app/frontend
COPY frontend/package.json frontend/pnpm-lock.yaml frontend/pnpm-workspace.yaml ./
RUN corepack enable pnpm && pnpm install --frozen-lockfile --ignore-scripts --prod=false
COPY frontend/ ./
RUN pnpm run build

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bulk_file_importer ./cmd/bulk_file_importer

FROM gcr.io/distroless/static-debian12:nonroot AS web
WORKDIR /app
ENV RAILS_ENV=production PORT=8080
COPY --from=build /out/bulk_file_importer /usr/local/bin/
COPY public/ public/
COPY --from=frontend /app/frontend/dist/ public/
EXPOSE 8080
ENTRYPOINT ["bulk_file_importer"]
CMD ["server"]

FROM web AS worker
CMD ["jobs"]
