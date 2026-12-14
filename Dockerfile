FROM docker.io/library/golang:1.27 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags=-s -o /bomradar .

FROM scratch
COPY --from=build /bomradar /bomradar
USER 65534
EXPOSE 8023
ENTRYPOINT ["/bomradar", "-addr", ":8023"]
