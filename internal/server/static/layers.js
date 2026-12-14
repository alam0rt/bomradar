'use strict';

// The Bureau's national layers, on the street map: rain everywhere at once, and
// forecasts. Browsers fetch the tiles from the Bureau themselves, as it turns
// programs away.
//
// The tiles are 256 pixels like any web map's, but not on the same lines, so
// Leaflet's tile layer cannot place them. Each goes on as a picture with its
// corners where the server says they are.

const keptFrames = 12; // with their tiles, for a quick second time round

class NationalLayer {
  // onFailed is called with the time of a frame that cannot be shown here, and
  // onUnavailable once if not a single tile can be had.
  constructor(map, layer, grid, { onFailed, onUnavailable }) {
    Object.assign(this, { map, layer, grid, onFailed, onUnavailable });
    this.frames = new Map(); // by time in ms: { time, tiles: Map by name, wanted: [names], used }
    this.loaded = false;
    this.failures = 0; // of frames, before anything has loaded
    this.pane = map.getPane('national') ?? map.createPane('national');
    this.moved = () => this.shown && this.load(this.shown);
    map.on('moveend', this.moved);

    const finest = grid.at(-1), span = tileSpan(grid.length - 1);
    this.bounds = L.latLngBounds(corner(finest.left, finest.top),
      corner(finest.left + finest.width * span, finest.top - finest.height * span));
  }

  remove() {
    this.map.off('moveend', this.moved);
    for (const time of [...this.frames.keys()]) this.forget(time);
  }

  // show displays the frame at a time, loading it if need be.
  show(time) {
    this.shown = time && this.load(time).time;
    for (const frame of this.frames.values()) {
      for (const tile of frame.tiles.values()) tile.overlay.getElement()?.classList.toggle('shown', frame.time === this.shown);
    }
  }

  // ready reports whether a frame can be shown at once, and starts loading it
  // if it has not been.
  ready(time) {
    const frame = this.load(time);
    return frame.wanted.every(name => frame.tiles.get(name).state === 'loaded');
  }

  // keep forgets the frames at other times.
  keep(times) {
    const wanted = new Set(times.map(t => t.getTime()));
    for (const time of [...this.frames.keys()]) if (!wanted.has(time)) this.forget(time);
  }

  forget(time) {
    const frame = this.frames.get(+time);
    frame?.tiles.forEach(tile => tile.overlay.remove());
    this.frames.delete(+time);
  }

  // load puts a frame's tiles for the view on the map, if they are not there.
  load(time) {
    let frame = this.frames.get(+time);
    if (!frame) {
      const old = [...this.frames.values()].filter(f => f.time !== this.shown).sort((a, b) => a.used - b.used);
      for (const f of old.slice(0, Math.max(this.frames.size + 1 - keptFrames, 0))) this.forget(f.time);
      frame = { time, tiles: new Map() };
      this.frames.set(+time, frame);
    }
    frame.used = performance.now();
    frame.wanted = [];
    for (const { name, zoom, row, col } of this.inView()) {
      frame.wanted.push(name);
      if (frame.tiles.get(name)?.state === 'failed') { // when it was out of view: try again
        frame.tiles.get(name).overlay.remove();
        frame.tiles.delete(name);
      }
      if (frame.tiles.has(name)) continue;
      const url = new URL(this.layer.url);
      Object.entries({ TILEMATRIX: zoom, TILEROW: row, TILECOL: col, time: time.toISOString().replace(/\.\d+Z$/, 'Z') })
        .forEach(([key, value]) => url.searchParams.set(key, value));
      const level = this.grid[zoom], span = tileSpan(zoom);
      const left = level.left + col * span, top = level.top - row * span;
      const tile = { state: 'loading' };
      tile.overlay = L.imageOverlay(url.href, [corner(left, top), corner(left + span, top - span)],
        { pane: 'national', className: 'national', alt: '' })
        .on('load', () => this.settled(frame, tile, 'loaded'))
        .on('error', () => {
          if (tile.retried) return this.settled(frame, tile, 'failed');
          tile.retried = true;
          setTimeout(() => this.frames.get(+time) === frame && tile.overlay.setUrl(url.href), 1000);
        })
        .addTo(this.map);
      tile.overlay.getElement().classList.toggle('shown', frame.time === this.shown);
      frame.tiles.set(name, tile);
    }
    this.tidy(frame);
    return frame;
  }

  settled(frame, tile, state) {
    if (this.frames.get(+frame.time) !== frame) return; // forgotten meanwhile
    tile.state = state;
    if (state === 'loaded') this.loaded = true;
    this.tidy(frame);
    // A tile missing would look like clear weather, so the whole frame goes.
    if (state === 'failed' && frame.wanted.some(name => frame.tiles.get(name) === tile)) {
      this.forget(frame.time);
      this.onFailed(frame.time);
      if (!this.loaded && ++this.failures === 3) this.onUnavailable();
    }
  }

  // tidy takes away tiles that are no longer in view, once the ones that are
  // have arrived: till then, those of the last view fill in.
  tidy(frame) {
    const wanted = new Set(frame.wanted);
    if (frame.wanted.some(name => frame.tiles.get(name).state === 'loading')) return;
    for (const [name, tile] of frame.tiles) {
      if (wanted.has(name)) continue;
      tile.overlay.remove();
      frame.tiles.delete(name);
    }
  }

  // inView lists the grid's tiles that cover the map, at the zoom level that
  // is nearest the map's, or the finest there is.
  inView() {
    const zoom = Math.min(Math.max(Math.round(this.map.getZoom()), 0), this.grid.length - 1);
    const level = this.grid[zoom], span = tileSpan(zoom);
    const view = this.map.getBounds();
    const nw = L.CRS.EPSG3857.project(view.getNorthWest()), se = L.CRS.EPSG3857.project(view.getSouthEast());
    const cols = [Math.floor((nw.x - level.left) / span), Math.floor((se.x - level.left) / span)];
    const rows = [Math.floor((level.top - nw.y) / span), Math.floor((level.top - se.y) / span)];
    const tiles = [];
    for (let row = Math.max(rows[0], 0); row <= Math.min(rows[1], level.height - 1); row++) {
      for (let col = Math.max(cols[0], 0); col <= Math.min(cols[1], level.width - 1); col++) {
        tiles.push({ name: `${zoom}/${row}/${col}`, zoom, row, col });
      }
    }
    return tiles;
  }
}

// tileSpan is how wide a tile is at a zoom level, in metres on the map.
const tileSpan = zoom => 2 * Math.PI * 6378137 / 2 ** zoom;

const corner = (x, y) => L.CRS.EPSG3857.unproject(L.point(x, y));

// keyText shortens a colour band's label to where it starts: "2 - 3" to "2".
const keyText = label => label.replace(/^less than /, '<').replace(/^> /, '>').replace(/ - .*/, '');
