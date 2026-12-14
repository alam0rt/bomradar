# BoM Radar Enhanced

The Bureau of Meteorology's old radar loop pages, served from your own machine
to a browser or to `curl`, with a few extras:

- colour palettes for the rain, two of them colour-blind friendly
- dark mode, map included
- adjustable rain opacity
- "Find my radar", which goes to the nearest radar and marks where you are
- weather observations on the map and in a table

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
| `/api/IDR023`, `/api/radars`, `/api/palettes` | What the page itself uses          |

Text output needs a terminal with 24-bit colour. Doppler wind always has the
Bureau's colours, because the two ends of its scale are opposite directions.

Your location for "Find my radar" stays in your browser. Browsers only offer it
on https sites and localhost.

## Where the data comes from

Everything comes from the Bureau's public FTP server, `ftp.bom.gov.au`, when
somebody asks for it, and is cached in memory. The website itself asks not to be
read by programs (`robots.txt`), so it is not used. That means:

- Notices about planned radar maintenance are not shown. If images stop
  arriving the page says so, and links to the official one.
- The national composite view is not included.

Images and observations are © Commonwealth of Australia, Bureau of Meteorology,
and none are included here. Check the [Bureau's terms](http://www.bom.gov.au/copyright)
before making this available to the public.

## Code

- `internal/bom`: FTP client, cache, list of radars, observations
- `internal/render`: terminal and PNG output, colour palettes
- `internal/server`: HTTP, and the web page in `static/`

`go test ./...` does not use the network. Pushing a tag such as `v1.2.3` builds
and publishes a release.
