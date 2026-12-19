# Base images op digest gepind (multi-arch index, opgevraagd 19-12-2026):
# een overschreven tag kan zo geen andere code in de add-on brengen.
# Bijwerken: nieuwe digest opvragen en hier vervangen.
FROM golang:1.25-alpine@sha256:1ae0735f00daffa3aaf1363a5184c0d2dc55c78e3db4ec70241cdac97bf84b59 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
ARG BUILD_VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${BUILD_VERSION}" -o /slimhuys-eebus .

FROM alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f
# Draait bewust als root: /data (certificaat, gekozen apparaat) is in een
# HA-add-on van root, en een wissel naar een andere gebruiker kan bestaande
# installaties hun EEBUS-certificaat (en dus het vertrouwen in de
# fabrikant-app) laten verliezen. Zie docs/SECURITY.md.
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /slimhuys-eebus /usr/bin/slimhuys-eebus
CMD ["/usr/bin/slimhuys-eebus"]
