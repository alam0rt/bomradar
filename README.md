# BoM Radar Enhanced

The Bureau of Meteorology's old radar loop pages, served from your own machine
to a browser or to `curl`, with a few extras:

- a street map to drag and zoom, down to your own street, with the rain on top
- colour palettes for the rain, two of them colour-blind friendly
- dark mode, map included
- adjustable rain opacity
- "Find my radar", which goes to the nearest radar and marks where you are
- weather observations on the map and in a table
- "Share this view", for a link to the same map, place and settings

Unofficial, and not connected with the Bureau.

## Run

Download a [release](https://github.com/alam0rt/bomradar/releases), or with Go
1.26 or later:

    go install github.com/alam0rt/bomradar@latest

Start `bomradar`, then browse to <http://localhost:8023>, or:

    curl localhost:8023                             # radar map and weather in the terminal
    curl localhost:8023/sydney/256                  # another radar, another range
    curl 'localhost:8023/?palette=viridis&dark'     # other colours, on a dark map
    curl -N 'localhost:8023/?loop'                  # animated; Ctrl-C to stop
    curl localhost:8023/help                        # every radar, view, palette and option

| Flag       | Default          |                                           |
|------------|------------------|-------------------------------------------|
| `-addr`    | `127.0.0.1:8023` | Use `:8023` to let other machines connect |
| `-home`    | `IDR023`         | What `/` shows, by the Bureau's product ID |
| `-tiles`   | OpenStreetMap's  | Where browsers get the street map, like `https://tile.openstreetmap.org/{z}/{x}/{y}.png`; empty for none |
| `-version` |                  | Print the version and exit                |

Or with Docker:

    docker build -t bomradar . && docker run -d -p 127.0.0.1:8023:8023 bomradar

## Addresses

| Path                                 |                                             |
|--------------------------------------|---------------------------------------------|
| `/`, `/IDR023`, `/melbourne/doppler` | The page for browsers, text for anything else |
| `?format=text`, `?w=120`, `?loop`    | Text, map width in characters, animation    |
| `?format=kitty`                      | A real picture in kitty, Ghostty or WezTerm |
| `?format=png`, `?format=json`        | The latest image; everything as data        |
| `?palette=nexrad`, `?dark`           | Colours, for text and pictures              |
| `/products/IDR023.loop.shtml`        | Redirects, so old links work with a new host |
| `/api/IDR023`, `/api/radars`, `/api/palettes`, `/api/map` | What the page itself uses          |

Text output needs a terminal with 24-bit colour. Doppler wind always has the
Bureau's colours, because the two ends of its scale are opposite directions.

Your location, for "Find my radar" and "Zoom to my location", is kept in your
browser and not sent to this server. Browsers only offer it on https sites and
localhost.

"Share this view" makes a link with the radar, the map and where it is zoomed to,
and everything under Appearance and Map features. It always opens on the latest
images. Whoever opens it keeps their own settings: the link's apply to that tab
only. The link has the place you have zoomed to, but not "My location".

Animations in the terminal stop after an hour. Ten can run at once, and three
for any one address. Behind a proxy, have it send the visitor's address as
`X-Real-IP`, or everybody counts as one.

## The street map

Choose "Streets" above the map, which then fills the window. The radar images
are reshaped to fit, as the Bureau's maps and web maps are drawn in different
projections.

Zooming in does not make the radar any sharper: each square of rain is 500 m
across in the 64 km view, 1 km at 128 km, 2 km at 256 km and 4 km at 512 km.
The view stays put when you switch between them.

"Rain style" is how those squares are drawn:

- Squares: as measured.
- Smooth: rounded off, in the legend's colours, and unchanged at the middle of
  each square. Where exactly an edge runs between two squares is a guess.
- Realistic: with ragged edges and patches. These are made up, to look like
  rain, so do not go by them to tell whether it is raining on your street. Not
  for rainfall totals.

Doppler wind is always squares, and so is everything where the browser has no
WebGL 2 or the squares are too small to tell.

Browsers fetch the map from OpenStreetMap themselves, so OpenStreetMap can see
which places they look at. Nothing is fetched from there until somebody chooses
the street map. Their server is free to use but
[has rules](https://operations.osmfoundation.org/policies/tiles/) and no
guarantees; for a busy site, set `-tiles` to another one.

## Where the data comes from

Everything comes from the Bureau's public FTP server, `ftp.bom.gov.au`, when
somebody asks for it, and is cached in memory. The website itself asks not to be
read by programs (`robots.txt`), so it is not used.

Notices about planned radar maintenance and the national view are not shown. If
images stop arriving the page says so, and links to the official one.

Images and observations are © Commonwealth of Australia, Bureau of Meteorology,
and none are included here. Check the [Bureau's terms](http://www.bom.gov.au/copyright)
before making this available to the public.

The street map is © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright)
and shown with [Leaflet](https://leafletjs.com), which is included under its own
[licence](internal/server/static/leaflet-LICENSE.txt).

## Code

- `internal/bom`: FTP client, cache, list of radars, observations
- `internal/render`: terminal and PNG output, colour palettes
- `internal/server`: HTTP, and the web page in `static/`

`go test ./...` does not use the network. Pushing a tag such as `v1.2.3` builds
and publishes a release.
