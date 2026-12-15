'use strict';

// The street map: OpenStreetMap, to drag and zoom, under the radar images.
//
// The Bureau draws its images in an azimuthal equidistant projection and web
// maps are Mercator, so the images do not fit by scaling alone: at 512 km they
// would be tens of kilometres out. Instead, each pixel on the screen is looked
// up in the image. That also keeps the radar's squares sharp at any zoom, and
// rain.js can round them off.

const streetZoom = { min: 4, max: 19, mine: 16 };
const bannerHeight = 16, captionHeight = 20; // text on the images, in pixels

// Leaflet is only fetched by those who use the street map.
function loadLeaflet() {
  const style = element('link', { rel: 'stylesheet', href: '/static/leaflet-1.9.4.css' });
  const script = element('script', { src: '/static/leaflet-1.9.4.js' });
  return Promise.all([style, script].map(e => new Promise((resolve, reject) => {
    e.onload = resolve;
    e.onerror = () => reject(new Error(`could not load ${e.src || e.href}`));
    document.head.prepend(e); // before style.css, which adjusts it
  })));
}

class StreetMap {
  // onMove is called whenever places have moved on the screen, onClick with the
  // place clicked, onMine for the "my location" button, and onFail if no tiles
  // can be had.
  constructor(box, tiles, { onMove, onClick, onMine, onFail }) {
    this.onMove = onMove;
    this.canvas = element('canvas', { className: 'rain' });
    this.style = 'squares';
    this.map = L.map(box, { minZoom: streetZoom.min, maxZoom: streetZoom.max });
    this.map.attributionControl.setPrefix(false);

    let loaded = false, failures = 0;
    L.tileLayer(tiles, {
      maxZoom: streetZoom.max,
      attribution: 'Map © <a href="https://www.openstreetmap.org/copyright">OpenStreetMap contributors</a> | Weather © Bureau of Meteorology',
    }).on('tileload', () => { loaded = true; })
      .on('tileerror', () => { if (!loaded && ++failures === 4) onFail(); })
      .addTo(this.map);

    // Beyond the image nothing is known, which must not look like no rain.
    this.outside = L.polygon([], { className: 'outside', interactive: false, weight: 1 }).addTo(this.map);
    this.rings = L.polyline([], { className: 'rings', interactive: false, weight: 1 });
    box.append(this.canvas);

    const buttons = L.control({ position: 'topleft' });
    buttons.onAdd = () => {
      const button = (text, title, onclick) => element('a', { href: '#', role: 'button', textContent: text, title, ariaLabel: title,
        onclick: e => { e.preventDefault(); onclick(); } });
      const bar = element('div', { className: 'leaflet-bar' },
        button('◎', 'Zoom to my location', onMine),
        button('⤢', 'Show all of the radar, or of Australia', () => this.showAll()));
      L.DomEvent.disableClickPropagation(bar);
      return bar;
    };
    buttons.addTo(this.map);

    // The page's layout can change the size of the box as well as the window's can.
    this.resized = new ResizeObserver(() => this.map.invalidateSize());
    this.resized.observe(box);
    this.map.on('move resize', () => this.moved());
    this.map.on('zoomanim', e => this.animateZoom(e));
    this.map.on('moveend', () => this.remember());
    this.map.on('click', e => onClick({ lat: e.latlng.lat, lon: e.latlng.lng }));
  }

  remove() {
    this.resized.disconnect();
    this.map.remove();
  }

  // setRadar is needed once radar has been fetched, before anything is drawn.
  setRadar() {
    const line = (x0, y0, x1, y1) => Array.from({ length: 33 }, (_, i) =>
      this.latLng({ x: x0 + (x1 - x0) * i / 32, y: y0 + (y1 - y0) * i / 32 }));
    const [top, size] = [bannerHeight, imageSize];
    this.edge = [...line(0, top, size, top), ...line(size, top, size, size), ...line(size, size, 0, size), ...line(0, size, 0, top)];
    this.bounds = L.latLngBounds(this.edge);
    this.drawOutside();

    // The same rings as on the Bureau's maps.
    const every = { 64: 20, 128: 50, 256: 100, 512: 200 }[radar.range_km] ?? 50;
    const rings = [];
    for (let km = every; km <= radar.range_km; km += every) {
      const r = km / radar.range_km * size / 2;
      rings.push(Array.from({ length: 121 }, (_, i) =>
        this.latLng({ x: size / 2 + r * Math.sin(i * Math.PI / 60), y: size / 2 - r * Math.cos(i * Math.PI / 60) })));
    }
    this.rings.setLatLngs(rings);

    // Stay put when going to another view or a radar that covers the same place.
    const last = JSON.parse(sessionStorage.getItem('street-view') || 'null');
    const at = last && pixelAt(last);
    if (at && (this.national ? this.national.contains([last.lat, last.lon]) : onImage(at))) this.map.setView([last.lat, last.lon], last.zoom);
    else this.showAll();
  }

  // setNational is for a national layer covering bounds, or null for the radar
  // image, which is then hidden. Rain is drawn on the image only.
  setNational(bounds) {
    this.national = bounds;
    this.canvas.hidden = Boolean(bounds);
    this.map.setMinZoom(bounds ? 2 : streetZoom.min);
    this.drawOutside();
  }

  // Beyond what is shown nothing is known, which must not look like no rain.
  drawOutside() {
    const world = [[-85, -180], [-85, 360], [85, 360], [85, -180]];
    const n = this.national;
    if (n) this.outside.setLatLngs([world, [n.getNorthWest(), n.getNorthEast(), n.getSouthEast(), n.getSouthWest()]]);
    else if (this.edge) this.outside.setLatLngs([world, this.edge]);
  }

  latLng(point) {
    const { lat, lon } = coordinates(point);
    return [lat, lon];
  }

  showRings(on) {
    if (on) this.rings.addTo(this.map);
    else this.rings.remove();
  }

  showAll() {
    // Whole zoom levels are sharpest, but can be up to twice too far out.
    this.map.options.zoomSnap = 0;
    this.map.fitBounds(this.national ?? this.bounds, { animate: false });
    this.map.options.zoomSnap = 1;
    this.whole = { centre: this.map.getCenter(), zoom: this.map.getZoom() };
    this.remember();
  }

  showMine({ lat, lon }) {
    const zoom = Math.max(streetZoom.mine, this.map.getZoom());
    this.map.setView([lat, lon], zoom);
    // The map may still be on its way there when the page changes to another radar.
    sessionStorage.setItem('street-view', JSON.stringify({ lat, lon, zoom }));
  }

  // The view is kept for this tab only, and not in the address. shareLink reads it.
  remember() {
    const { lat, lng } = this.map.getCenter(), zoom = this.map.getZoom();
    if (this.whole && !this.national && zoom === this.whole.zoom && this.map.getCenter().distanceTo(this.whole.centre) < 1000) {
      sessionStorage.removeItem('street-view');
    } else {
      sessionStorage.setItem('street-view', JSON.stringify({ lat, lon: lng, zoom }));
    }
  }

  moved() {
    this.canvas.style.transition = this.canvas.style.transform = '';
    this.centre = this.map.getCenter();
    this.zoom = this.map.getZoom();
    const { x, y } = this.map.getSize();
    this.canvas.width = Math.round(x * devicePixelRatio);
    this.canvas.height = Math.round(y * devicePixelRatio);
    this.pixels = this.places = null;
    this.draw();
    this.onMove();
  }

  // Leaflet slides its own layers into place over a quarter of a second. Do the
  // same to what is drawn now. A move event follows.
  animateZoom({ center, zoom }) {
    const by = this.map.project(this.centre, zoom).subtract(this.map.project(center, zoom));
    this.canvas.style.transition = 'transform .25s cubic-bezier(0, 0, .25, 1)';
    this.canvas.style.transform = `translate(${by.x}px, ${by.y}px) scale(${2 ** (zoom - this.zoom)})`;
    this.onMove(true);
  }

  // findPixels works out which of the image's pixels, if any, is under each of
  // the screen's. It only changes when the map moves, not with each frame.
  findPixels() {
    const { width, height } = this.canvas;
    this.pixels = new Int32Array(width * height);
    const rad = Math.PI / 180;
    const sin0 = Math.sin(radar.lat * rad), cos0 = Math.cos(radar.lat * rad);
    const scale = 6371 * (imageSize / 2) / radar.range_km; // pixels per radian
    const sinLon = new Float64Array(width), cosLon = new Float64Array(width);
    for (let x = 0; x < width; x++) {
      const lon = (this.map.containerPointToLatLng([(x + 0.5) / devicePixelRatio, 0]).lng - radar.lon) * rad;
      sinLon[x] = Math.sin(lon);
      cosLon[x] = Math.cos(lon);
    }
    for (let y = 0, i = 0; y < height; y++) {
      const lat = this.map.containerPointToLatLng([0, (y + 0.5) / devicePixelRatio]).lat * rad;
      const sinLat = Math.sin(lat), cosLat = Math.cos(lat);
      for (let x = 0; x < width; x++, i++) {
        const east = cosLat * sinLon[x];
        const north = cos0 * sinLat - sin0 * cosLat * cosLon[x];
        const sin = Math.sqrt(east * east + north * north);
        const k = sin < 1e-12 ? scale : scale * Math.atan2(sin, sin0 * sinLat + cos0 * cosLat * cosLon[x]) / sin;
        const px = Math.floor(imageSize / 2 + east * k), py = Math.floor(imageSize / 2 - north * k);
        this.pixels[i] = px >= 0 && px < imageSize && py >= 0 && py < imageSize ? py * imageSize + px : -1;
      }
    }
  }

  // findPlaces does the same for a grid of points, which is plenty for rain.js
  // to work out the rest.
  findPlaces() {
    const { x: width, y: height } = this.map.getSize();
    this.places = new Float32Array(2 * rainGrid ** 2);
    for (let i = 0; i < rainGrid ** 2; i++) {
      const across = i % rainGrid / (rainGrid - 1), down = Math.floor(i / rainGrid) / (rainGrid - 1);
      const { lat, lng } = this.map.containerPointToLatLng([across * width, down * height]);
      const { x, y } = pixelAt({ lat, lon: lng });
      this.places.set([x, y], 2 * i);
    }
  }

  // show displays a radar image, an img element, or nothing. colours are those
  // of its levels, lowest first.
  show(img, colours) {
    this.img = img;
    this.colours = colours;
    this.draw();
  }

  // setStyle chooses squares, smooth or realistic rain. The radar's squares are
  // cell pixels of the image across.
  setStyle(style, cell) {
    this.style = style;
    this.cell = cell;
    this.draw();
  }

  draw() {
    if (!this.centre || !radar) return; // nowhere yet
    const { width, height } = this.canvas;
    const context = this.canvas.getContext('2d');
    if (!this.img?.complete || !this.img.naturalWidth) return context.clearRect(0, 0, width, height);
    if (this.colours && this.paint(context)) return;
    if (!this.pixels) this.findPixels();
    const from = radarColours(this.img);
    const picture = context.createImageData(width, height);
    const to = new Uint32Array(picture.data.buffer);
    for (let i = 0; i < to.length; i++) {
      if (this.pixels[i] >= 0) to[i] = from[this.pixels[i]];
    }
    context.putImageData(picture, 0, 0);
  }

  // paint has the graphics card do it, in any style. Without one, which it
  // reports, the rest of draw does squares, slowly on a big screen.
  paint(context) {
    const rain = rainPainter();
    if (!rain) return false;
    if (!this.places) this.findPlaces();
    // Small squares have nothing to round off, and lone ones would fade away.
    const pixelsAcross = this.places[2 * (rainGrid - 1)] - this.places[0];
    const small = this.cell * this.map.getSize().x / pixelsAcross < 3;
    const { width, height } = this.canvas;
    rain.paint({
      width, height, places: this.places, colours: this.colours,
      cells: rainCells(this.img, this.colours, this.cell), cell: this.cell,
      kmPerPixel: radar.range_km / (imageSize / 2), style: small ? 'squares' : this.style,
    });
    context.clearRect(0, 0, width, height);
    context.drawImage(rain.canvas, 0, 0);
    return true;
  }
}

const colours = new WeakMap(); // by img element

// radarColours returns an image's pixels, without the Bureau's text.
function radarColours(img) {
  if (colours.has(img)) return colours.get(img);
  const context = element('canvas', { width: imageSize, height: imageSize }).getContext('2d');
  context.drawImage(img, 0, 0);
  const { data } = context.getImageData(0, 0, imageSize, imageSize);
  const pixels = new Uint32Array(data.buffer);
  pixels.fill(0, 0, bannerHeight * imageSize);
  for (let i = (imageSize - captionHeight) * imageSize; i < pixels.length; i++) {
    const [r, g, b] = data.subarray(4 * i, 4 * i + 3);
    if (r < 128 && r === g && g === b) pixels[i] = 0; // the caption is black, some with grey edges
  }
  colours.set(img, pixels);
  return pixels;
}
