FROM golang:1.26-bookworm AS build
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/*.go backend/schema.sql ./
RUN CGO_ENABLED=0 go build -trimpath -o /out/jospat .

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY *.html *.css *.js ./
COPY landing/ ./landing/
COPY audio/ ./audio/
COPY vendor/note-editor.js ./vendor/note-editor.js
COPY --from=build /out/jospat /app/backend/jospat
WORKDIR /app/backend
ENV JOSPAT_ADDR=0.0.0.0:8080
EXPOSE 8080
ENTRYPOINT ["/app/backend/jospat"]
CMD ["serve"]
