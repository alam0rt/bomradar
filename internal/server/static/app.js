'use strict';

const $ = id => document.getElementById(id);

function element(tag, props = {}, ...children) {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...children);
  return e;
}

const productID = location.pathname.slice(1);
const viewSuffix = productID.slice(-1);
const imageSize = 512;
const refreshMs = 60_000;

let radar; // the last reply from /api

// ---- Appearance ----

$('dark').checked = settings.get('dark') === '1';
$('dark').onchange = () => {
  settings.set('dark', $('dark').checked ? '1' : '0');
  document.documentElement.classList.toggle('dark', $('dark').checked);
  recolour();
};

// The street map has its own opacity: solid rain would hide the streets.
const opacityKey = () => street ? 'street-opacity' : 'opacity';
$('opacity').oninput = () => {
  settings.set(opacityKey(), $('opacity').value);
  setOpacity();
};

function setOpacity() {
  $('opacity').value = settings.get(opacityKey());
  (national?.pane ?? street?.canvas ?? frameBox).style.opacity = $('opacity').value / 100;
}

let palette = settings.get('palette');
$('palette').onchange = () => {
  palette = $('palette').value;
  settings.set('palette', palette);
  recolour();
};

async function listPalettes() {
  const palettes = await (await fetch('/api/palettes')).json();
  $('palette').append(...palettes.map(p => element('option', { value: p.slug, textContent: p.label })));
  if (!palettes.some(p => p.slug === palette)) { // saved by some other version
    palette = palettes[0].slug;
    recolour();
  }
  $('palette').value = palette;
  setPaletteChoice();
}

function setPaletteChoice() {
  const fixed = layer ? 'The Bureau colours its national layers itself'
    : viewSuffix === 'I' ? 'Doppler wind is always in the Bureau\'s colours' : '';
  $('palette').disabled = Boolean(fixed);
  $('palette').title = fixed;
}

// Only the street map can be zoomed in far enough for this to matter. Wind stays
// as squares: between opposite directions there need not be a calm. Totals are
// there to be read, so no detail is made up for them.
$('rain-style').value = settings.get('rain-style');
$('rain-style').onchange = () => {
  settings.set('rain-style', $('rain-style').value);
  setRainStyle();
};

function setRainStyle() {
  const wind = viewSuffix === 'I', total = 'ABCD'.includes(viewSuffix);
  $('rain-style').disabled = !street || wind || Boolean(layer);
  $('rain-style').title = layer ? 'The Bureau draws its national layers itself'
    : wind ? 'Doppler wind is always squares' : street ? '' : 'For the street map';
  $('rain-style').querySelector('[value=realistic]').disabled = total;
  if (total && $('rain-style').value === 'realistic') $('rain-style').value = 'smooth'; // for this page only
  street?.setStyle(wind ? 'squares' : $('rain-style').value, wind || total ? 1 : 2);
}

// The server does the colouring, so that it is the same for every client. Dark
// only matters to the Bureau's maps and captions, not to the street map.
function styleQuery(dark = $('dark').checked) {
  const query = [];
  if (palette !== 'bureau') query.push('palette=' + encodeURIComponent(palette));
  if (dark) query.push('dark');
  return query.join('&');
}
const styled = (url, dark) => styleQuery(dark) ? `${url}?${styleQuery(dark)}` : url;

function recolour() {
  $('picture').href = `?format=png${styleQuery() && '&' + styleQuery()}`;
  drawLayers();
  if (radar) setFrames();
}

// ---- Map layers ----

// Bottom to top, with the radar images between the two lists.
const below = [['topography', 'Topography', true], ['waterways', 'Lakes & major rivers', false]];
const above = [
  ['range', 'Range', true],
  ['roads', 'Roads', false],
  ['rail', 'Railways', false],
  ['wthrDistricts', 'Forecast districts', false],
  ['catchments', 'River catchments', false],
  ['locations', 'Locations', true],
];
const features = [['observations', 'Weather observations', false], ['here', 'My location', true], ...below, ...above];

const map = $('map');
let street; // the StreetMap, while it is shown
let layers = [], grids = {}; // the national ones on offer, from /api/layers
let layer = null; // the one shown, if any
let national; // the NationalLayer that shows it
const layerImages = {};
const frameBox = element('div', { className: 'frames' });
const streetBox = element('div', { className: 'street', hidden: true });
const marks = element('div', { className: 'marks' });
const stationBox = element('div');
const originMark = element('div', { className: 'origin', hidden: true });
const hereMark = element('div', { className: 'here', hidden: true, title: 'Your location' });
const key = element('div', { className: 'key', hidden: true }); // for national layers
setOpacity();
setRainStyle();

function addLayer(name) {
  layerImages[name] = element('img', { alt: '', hidden: true });
  map.append(layerImages[name]);
}
addLayer('legend');
addLayer('background');
below.forEach(([name]) => addLayer(name));
map.append(frameBox);
above.forEach(([name]) => addLayer(name));
marks.append(stationBox, hereMark, originMark);
map.append(streetBox, marks, key);

const defaults = Object.fromEntries(features.map(([name, , on]) => [name, on]));
const shown = { ...defaults, ...JSON.parse(settings.get('features')) };

for (const [name, label] of features) {
  const box = element('input', { type: 'checkbox', id: 'f-' + name });
  box.onchange = () => setFeatures({ [name]: box.checked });
  $('features').append(element('label', {}, box, label));
}

function setFeatures(changes) {
  Object.assign(shown, changes);
  settings.set('features', JSON.stringify(shown));
  drawLayers();
}
const setAll = on => setFeatures(Object.fromEntries(features.map(([name]) => [name, on])));
$('hide-all').onclick = () => setAll(false);
$('show-all').onclick = () => setAll(true);
$('reset').onclick = () => setFeatures(defaults);

function drawLayers() {
  for (const [name] of features) {
    $('f-' + name).checked = shown[name];
    $('f-' + name).disabled = Boolean(street) && (!streetFeatures.includes(name) || layer && name === 'range');
  }
  map.classList.toggle('with-observations', shown.observations);
  street?.showRings(shown.range && !layer);
	if (!radar) {
		// National view can still work even when radar fails
		return;
	}
	drawHere();
	const urls = { ...radar.layers, legend: radar.legend };
	for (const [name, img] of Object.entries(layerImages)) {
		const on = name === 'legend' ? !layer : !street && (name === 'background' || shown[name]);
		img.hidden = !on;
		// Fetch only the layers that have been asked for.
		if (on && img.getAttribute('src') !== styled(urls[name])) {
			img.onerror = () => { img.hidden = true; };
			img.src = styled(urls[name]);
		}
	}
}

// ---- Street map ----

const streetFeatures = ['observations', 'here', 'range']; // the map has the rest

async function offerStreets() {
  const { tiles } = await (await fetch('/api/map')).json();
  if (!tiles) return;
  $('bases').hidden = false;
  $('base-bureau').onclick = () => { settings.set('base', 'bureau'); settings.set('layer', ''); showBureau(); };
  $('base-street').onclick = () => { settings.set('base', 'street'); showStreets(tiles); };
  await offerLayers(tiles);
  if (settings.get('base') === 'street') await showStreets(tiles);
}

let leaflet; // a promise, once asked for

async function showStreets(tiles) {
  try {
    await (leaflet ??= loadLeaflet());
  } catch (e) {
    leaflet = null;
    return notice(`Could not open the street map: ${e.message}`);
  }
  if (street || settings.get('base') !== 'street') return; // clicked again meanwhile
  streetBox.hidden = false;
  document.body.classList.add('wide'); // before the map measures its box
  street = new StreetMap(streetBox, tiles, {
    onMove: zooming => { marks.hidden = Boolean(zooming); if (!zooming) placeMarks(); },
    onClick: place => setOrigin(pixelAt(place), true),
    onMine: () => findMe(me => {
      if (!street) return;
      street.showMine(me);
      if (!onImage(pixelAt(me))) goToNearest(me); // which opens at the same place
    }),
    onFail: () => { showBureau(); notice('The street map is not available at the moment, so this is the Bureau\'s.'); },
  });
  pickLayer();
  if (radar) street.setRadar();
  baseChanged();
}

function showBureau() {
  street?.remove();
  street = null;
  pickLayer();
  streetBox.replaceChildren();
  streetBox.hidden = true;
  document.body.classList.remove('wide');
  marks.hidden = false;
  baseChanged();
}

function baseChanged() {
  $('base-street').setAttribute('aria-pressed', Boolean(street));
  $('base-bureau').setAttribute('aria-pressed', !street);
  frameBox.hidden = Boolean(street);
  setOpacity();
  setRainStyle();
  setPaletteChoice();
  drawKey();
  drawLayers();
  if (!radar) return;
  setFrames();
  placeMarks();
}

// ---- National layers ----

// The Bureau's weather for all of Australia, which goes on the street map in
// place of this radar's.

let unavailable = false; // the Bureau's map service could not be reached

async function offerLayers(tiles) {
  await refreshLayers();
  if (!layers.length) return;
  const groups = new Map();
  for (const l of layers) {
    if (!groups.has(l.category)) groups.set(l.category, element('optgroup', { label: l.category }));
    groups.get(l.category).append(element('option', { value: l.id, textContent: l.name }));
  }
  $('layer').append(...groups.values());
  $('national').hidden = $('national-credit').hidden = false;
  $('layer').onchange = async () => {
    settings.set('layer', $('layer').value);
    unavailable = false;
    if (!street) {
      settings.set('base', 'street');
      return showStreets(tiles);
    }
    await refreshLayers();
    // Recheck the selection after refresh in case layers changed
    const wantedId = settings.get('layer');
    layer = layers.find(l => l.id === wantedId) ?? null;
    pickLayer();
    baseChanged();
  };
}

async function refreshLayers() {
  try {
    ({ layers, grids } = await (await fetch('/api/layers')).json());
  } catch {
    return; // keep the times there are
  }
  if (layer) layer = national.layer = layers.find(l => l.id === layer.id);
}

// pickLayer shows the national layer chosen, if any, and if the street map is.
function pickLayer() {
  national?.remove();
  national = null;
  const id = street && !unavailable ? settings.get('layer') : '';
  layer = layers.find(l => l.id === id) ?? null;
  // Safety check: if grids missing (server restarted without -wmts), clear layer
  if (layer && !grids?.[layer.grid]) {
    layer = null;
  }
  $('layer').value = layer?.id ?? '';
  if (layer) {
    national = new NationalLayer(street.map, layer, grids[layer.grid], {
      onFailed: frameFailed,
      onUnavailable: () => {
        unavailable = true;
        pickLayer();
        baseChanged();
        notice('The Bureau\\'s map of all of Australia is not available at the moment, so this is the radar.');
      },
    });
  }
  street?.setNational(national?.bounds ?? null);
  $('length').options[0].textContent = layer?.forecast ? 'next 7' : 'last 7';
}

// frameFailed takes away a frame that could not be loaded. The next refresh
// tries it again.
function frameFailed(time) {
  const shownTime = frames[current]?.time;
  frames = frames.filter(f => f.time.getTime() !== time.getTime());
  const i = frames.findIndex(f => f.time === shownTime);
  showFrame(i >= 0 ? i : Math.min(current, frames.length - 1));
}

function drawKey() {
  key.hidden = !layer;
  if (!layer) return;
  const bands = layer.key.map(({ label, colour }) => {
    const band = element('i', { textContent: keyText(label), title: `${label} ${layer.unit}` });
    band.style.borderTopColor = colour;
    return band;
  });
  key.replaceChildren(element('b', { textContent: bands.length ? `${layer.name}, ${layer.unit}` : `${layer.name}, shown by arrows` }),
    element('span', {}, ...bands));
}

// ---- Animation ----

let frames = []; // { url, time, img }, oldest first
let current = 0;
let playing = true;
let sweeping = false;
let direction = 1;
let delay = 300;
let timer;

$('length').value = settings.get('length');
$('length').onchange = () => {
  settings.set('length', $('length').value);
  setFrames();
};

function setFrames() {
  const old = new Map(frames.map(f => [f.url, f]));
  const atEnd = current >= frames.length - 1;
  const currentTime = frames[current]?.time.getTime();
  const count = Number($('length').value);
  const listed = !layer ? radar.frames.slice(-count)
    : (layer.forecast ? layer.times.slice(0, count || undefined) : layer.times.slice(-count))
      .map(time => ({ url: `${layer.id} ${time}`, time }));
  frames = listed.map(({ url, time }) => {
    if (!layer) url = styled(url, $('dark').checked && !street);
    if (old.has(url)) return old.get(url);
    if (layer) return { url, time: new Date(time) };
    const frame = { url, time: new Date(time), colours: radar.colours[palette], img: element('img', { alt: '', src: url }) };
    frame.img.onload = () => { if (frame === frames[current]) street?.show(frame.img, frame.colours); };
    frame.img.onerror = () => { // try again at the next refresh
      frames = frames.filter(f => f !== frame);
      frame.img.remove();
      showFrame(Math.min(current, frames.length - 1));
    };
    return frame;
  });
  frameBox.replaceChildren(...frames.filter(f => f.img).map(f => f.img));
  national?.keep(frames.map(f => f.time));
  // Observations start at the newest, and forecasts at the soonest.
  const i = frames.findIndex(f => f.time.getTime() === currentTime);
  showFrame(layer?.forecast ? Math.max(i, 0) : atEnd || i < 0 ? frames.length - 1 : i);
}

function showFrame(i) {
  current = Math.max(i, 0);
  const frame = frames[current];
  frames.forEach(f => f.img?.classList.toggle('shown', f === frame));
  street?.show(frame?.img, frame?.colours);
  national?.show(frame?.time);
  $('frame-number').textContent = !frame ? 'No images' : `${layer?.forecast ? 'Forecast' : 'Frame'} ${current + 1} of ${frames.length}`;
  $('frame-time').textContent = frame ? localTime(frame.time) : '';
}

function localTime(date) {
  return new Intl.DateTimeFormat('en-AU', {
    timeZone: radar.timezone, hour: '2-digit', minute: '2-digit', hourCycle: 'h23',
    day: '2-digit', month: '2-digit', year: 'numeric', timeZoneName: 'short',
  }).format(date).replace(/^(.*), (.*)$/, '$2 $1');
}

function advance() {
  const last = frames.length - 1;
  let by = sweeping ? direction : 1;
  if (sweeping && current === last) by = -1;
  if (sweeping && current === 0) by = 1;
  const next = (current + by + frames.length) % frames.length;
  // A national layer has too many tiles to load all its frames at once.
  if (last > 0 && (national ? national.ready(frames[next].time) : frames.every(f => f.img.complete))) {
    direction = by;
    showFrame(next);
  }
  schedule();
}

function schedule() {
  clearTimeout(timer);
  // Pause on the newest image, as the Bureau's page does.
  if (playing) timer = setTimeout(advance, current === frames.length - 1 ? delay * 3 : delay);
}

function setPlaying(on) {
  playing = on;
  $('play').classList.toggle('playing', on);
  schedule();
}

function step(by) {
  setPlaying(false);
  if (frames.length) showFrame((current + by + frames.length) % frames.length);
}

function changeDelay(by) {
  delay = Math.min(4000, Math.max(50, delay + by));
  schedule();
}

$('play').onclick = () => setPlaying(!playing);
$('back').onclick = () => step(-1);
$('forward').onclick = () => step(1);
$('slower').onclick = () => changeDelay(50);
$('faster').onclick = () => changeDelay(-50);
$('sweep').onclick = () => {
  sweeping = !sweeping;
  $('sweep').setAttribute('aria-pressed', sweeping);
};

document.addEventListener('keydown', e => {
  if (e.ctrlKey || e.altKey || e.metaKey || e.target.closest('select, input')) return;
  if (e.key !== ' ' && e.target.closest('.street')) return; // the same keys move and zoom it
  const button = { ArrowLeft: 'back', ArrowRight: 'forward', ' ': 'play', '-': 'slower', '+': 'faster', '=': 'faster' }[e.key];
  // Space already presses whichever button has focus.
  if (!button || (e.key === ' ' && e.target.closest('button, a'))) return;
  e.preventDefault();
  $(button).click();
});

// ---- Pointer ----

const origin = { x: imageSize / 2, y: imageSize / 2 }; // in image pixels

// Where the pointer is in image pixels, or null when it is over the legend.
function pointerPosition(e) {
  if (street) {
    if (e.clientY > streetBox.getBoundingClientRect().bottom) return null;
    const { lat, lng } = street.map.mouseEventToLatLng(e);
    return pixelAt({ lat, lon: lng });
  }
  const box = map.getBoundingClientRect();
  const scale = imageSize / box.width;
  const point = { x: (e.clientX - box.left) * scale, y: (e.clientY - box.top) * scale };
  return point.y > imageSize ? null : point;
}

// How far b is from a, in km east and north.
function offset(a, b) {
  const kmPerPixel = radar.range_km / (imageSize / 2);
  return { east: (b.x - a.x) * kmPerPixel, north: (a.y - b.y) * kmPerPixel };
}

const bearingOf = ({ east, north }) => (Math.atan2(east, north) * 180 / Math.PI + 360) % 360;
const eastText = km => `${Math.abs(Math.round(km))} km ${Math.round(km) < 0 ? 'West' : 'East'}`;
const northText = km => `${Math.abs(Math.round(km))} km ${Math.round(km) < 0 ? 'South' : 'North'}`;

// The maps are azimuthal equidistant: straight lines from the radar, at the
// centre, have their true length and bearing.
function coordinates(point) {
  const { east, north } = offset({ x: imageSize / 2, y: imageSize / 2 }, point);
  const rad = Math.PI / 180;
  const angle = Math.hypot(east, north) / 6371;
  const bearing = Math.atan2(east, north);
  const lat0 = radar.lat * rad;
  const lat = Math.asin(Math.sin(lat0) * Math.cos(angle) + Math.cos(lat0) * Math.sin(angle) * Math.cos(bearing));
  const lon = radar.lon * rad + Math.atan2(
    Math.sin(bearing) * Math.sin(angle) * Math.cos(lat0),
    Math.cos(angle) - Math.sin(lat0) * Math.sin(lat));
  return { lat: lat / rad, lon: lon / rad };
}

// The reverse: where a place is on the image, which may be outside it.
function pixelAt({ lat, lon }) {
  const rad = Math.PI / 180;
  const lat0 = radar.lat * rad, lat1 = lat * rad, dlon = (lon - radar.lon) * rad;
  const bearing = Math.atan2(Math.sin(dlon) * Math.cos(lat1),
    Math.cos(lat0) * Math.sin(lat1) - Math.sin(lat0) * Math.cos(lat1) * Math.cos(dlon));
  const pixels = kmBetween(radar, { lat, lon }) / radar.range_km * (imageSize / 2);
  return { x: imageSize / 2 + pixels * Math.sin(bearing), y: imageSize / 2 - pixels * Math.cos(bearing) };
}

function kmBetween(a, b) {
  const rad = Math.PI / 180;
  const h = Math.sin((b.lat - a.lat) * rad / 2) ** 2
    + Math.cos(a.lat * rad) * Math.cos(b.lat * rad) * Math.sin((b.lon - a.lon) * rad / 2) ** 2;
  return 2 * 6371 * Math.asin(Math.sqrt(h));
}

map.addEventListener('pointermove', e => {
  const point = radar && pointerPosition(e);
  if (!point) return clearPointer();
  const from = offset(origin, point);
  const { lat, lon } = coordinates(point);
  $('p-east').textContent = eastText(from.east);
  $('p-north').textContent = northText(from.north);
  $('p-distance').textContent = `${Math.round(Math.hypot(from.east, from.north))} km away`;
  $('p-bearing').textContent = `Bearing ${Math.round(bearingOf(from)) % 360}°`;
  $('p-lat').textContent = `${Math.abs(lat).toFixed(3)}° ${lat < 0 ? 'S' : 'N'}`;
  $('p-lon').textContent = `${Math.abs(lon).toFixed(3)}° ${lon < 0 ? 'W' : 'E'}`;
});

function clearPointer() {
  for (const id of ['p-east', 'p-north', 'p-distance', 'p-bearing', 'p-lat', 'p-lon']) $(id).textContent = ' ';
}
map.addEventListener('pointerleave', clearPointer);

function setOrigin(point, marked) {
  Object.assign(origin, point);
  originMark.hidden = !marked;
  place(originMark, origin);
  const from = offset({ x: imageSize / 2, y: imageSize / 2 }, point);
  $('o-east').textContent = eastText(from.east);
  $('o-north').textContent = northText(from.north);
}
map.addEventListener('click', e => {
  if (!radar || street) return; // the street map can tell a click from the end of a drag
  const point = pointerPosition(e);
  if (point) setOrigin(point, true);
});
$('reset-origin').onclick = () => radar && setOrigin({ x: imageSize / 2, y: imageSize / 2 }, false);

// ---- My location ----

// Kept in this browser and never sent to the server.
const here = () => JSON.parse(localStorage.getItem('here') || 'null');

const onImage = ({ x, y }) => x >= 0 && x < imageSize && y >= 0 && y < imageSize;

function drawHere() {
  const point = radar && here() && pixelAt(here());
  hereMark.hidden = !(point && shown.here && (street || onImage(point)));
  if (point) place(hereMark, point);
}

function findMe(then) {
  if (!window.isSecureContext) return notice('Browsers only share your location with https sites and localhost.');
  navigator.geolocation.getCurrentPosition(({ coords }) => {
    const me = { lat: coords.latitude, lon: coords.longitude };
    localStorage.setItem('here', JSON.stringify(me));
    setFeatures({ here: true });
    then(me);
  }, e => notice(`Could not find your location: ${e.message || 'no reason given'}`), { timeout: 15_000, enableHighAccuracy: Boolean(street) }); // to find the street
}

function goToNearest(me) {
  const nearest = sites.filter(s => !s.backup).reduce((a, b) => kmBetween(me, b) < kmBetween(me, a) ? b : a);
  const id = `IDR${nearest.id}${viewSuffix}`;
  if (id !== productID) location.href = '/' + id;
}
$('locate').onclick = () => findMe(goToNearest);

// ---- Marks on the map ----

// Where a point of the image is on the map shown. The street map can be any size.
const shownAt = point => street ? street.map.latLngToContainerPoint(street.latLng(point)) : point;
const shownSize = () => street ? street.map.getSize() : { x: imageSize, y: imageSize };

// Percentages keep things in place when the map is scaled down.
function place(e, point) {
  const { x, y } = shownAt(point), size = shownSize();
  e.style.left = `${100 * x / size.x}%`;
  e.style.top = `${100 * y / size.y}%`;
}

function placeMarks() {
  if (!radar) return;
  drawHere();
  place(originMark, origin);
  placeStations();
}

// ---- Observations ----

const number = (v, digits = 0) => v == null ? '' : v.toFixed(digits);
const windText = o => o.wind_kmh == null ? '' : o.wind_kmh === 0 ? 'calm' : `${o.wind_dir ?? ''} ${number(o.wind_kmh)}`.trim();

let stations = []; // { o, mark }, nearest to the radar first

function placeStations() {
  const taken = [];
  for (const { o, mark } of stations) {
    place(mark, o);
    const at = shownAt(o);
    // Nearer stations win the space. Keep off the Bureau's copyright banner too.
    const fits = (street || at.y > 26) && !taken.some(t => Math.abs(t.x - at.x) < 50 && Math.abs(t.y - at.y) < 22);
    if (fits) taken.push(at);
    mark.classList.toggle('fits', fits);
  }
}

function drawObservations() {
  const rows = [];
  stations = radar.observations.map(o => {
    const mark = element('div', { className: 'station' },
      element('i', { className: 'temp', textContent: number(o.temp_c) }),
      element('i', { className: 'wind', textContent: windText(o) }),
      element('i', { className: 'rain', textContent: o.rain_since_9am_mm ? number(o.rain_since_9am_mm, 1) : '' }));
    const wind = windText(o) + (o.wind_kmh && o.gust_kmh != null ? `, gust ${number(o.gust_kmh)}` : '');
    const row = element('tr', {},
      element('td', { textContent: o.name }),
      element('td', { textContent: number(o.temp_c, 1) }),
      element('td', { textContent: wind }),
      element('td', { textContent: number(o.rain_since_9am_mm, 1) }));
    row.title = [
      o.apparent_temp_c != null && `Feels like ${number(o.apparent_temp_c, 1)} °C`,
      o.humidity_pct != null && `Humidity ${number(o.humidity_pct)}%`,
      `At ${localTime(new Date(o.time))}`,
    ].filter(Boolean).join('\n');
    row.onmouseenter = () => mark.classList.add('picked');
    row.onmouseleave = () => mark.classList.remove('picked');
    rows.push(row);
    return { o, mark };
  });
  stationBox.replaceChildren(...stations.map(s => s.mark));
  placeStations();
  $('observations').replaceChildren(...rows);
  $('obs-note').textContent = radar.observations_error ? 'Some observations could not be loaded.'
    : rows.length ? 'Rain is since 9 am. Point at a station to find it on the map.'
    : 'No observations available.';
}

// ---- Sharing ----

// The address has none of this until somebody asks for a link: where they have
// zoomed to may well be their home. settings.js reads it. The server knows
// palette and dark, so those work for curl as well.
function shareLink() {
  const query = [`map=${street ? 'street' : 'bureau'}`];
  const add = (name, setting) => {
    if (settings.get(setting) !== settings.usual[setting]) query.push(`${name}=${encodeURIComponent(settings.get(setting))}`);
  };
  const at = street && JSON.parse(sessionStorage.getItem('street-view') || 'null'); // null for the whole radar
  if (at) query.push(`at=${at.lat.toFixed(4)},${at.lon.toFixed(4)},${Number(at.zoom.toFixed(2))}`);
  add('palette', 'palette');
  if (settings.get('dark') === '1') query.push('dark');
  add('rain', 'rain-style');
  add('opacity', opacityKey());
  if (settings.get('length') === '0') query.push('frames=all');
  if (layer) query.push(`layer=${encodeURIComponent(layer.id)}`);
  for (const [name, on] of [['show', true], ['hide', false]]) {
    const changed = features.map(([f]) => f).filter(f => shown[f] === on && defaults[f] !== on);
    if (changed.length) query.push(`${name}=${changed}`);
  }
  return `${location.origin}/${productID}?${query.join('&')}`;
}

$('share').onclick = async () => {
  const url = shareLink();
  // Phones have a menu for this. Elsewhere, pasting is quicker.
  if (navigator.share && matchMedia('(pointer: coarse)').matches) {
    return navigator.share({ title: document.title, url }).catch(() => {}); // closed without choosing
  }
  try {
    await navigator.clipboard.writeText(url);
  } catch { // only https sites and localhost may
    prompt('Copy this link:', url);
    return;
  }
  $('share').textContent = 'Link copied';
  setTimeout(() => { $('share').textContent = 'Share this view'; }, 2000);
};

// ---- Everything else ----

const arrows = { NW: '↖', N: '↑', NE: '↗', W: '←', '': '', E: '→', SW: '↙', S: '↓', SE: '↘' };

function drawPage() {
  document.title = radar.title;
  $('title').textContent = radar.title;
  $('official').href = radar.official_page;
  const state = radar.state.toLowerCase();
  if (['nsw', 'nt', 'qld', 'sa', 'tas', 'vic', 'wa'].includes(state)) {
    $('warnings').href = `https://reg.bom.gov.au/${state}/warnings/`;
    $('warnings').textContent = `Current warnings for ${radar.state}`;
  }

  for (const rainfall of [false, true]) {
    $(rainfall ? 'rainfall-views' : 'radar-views').replaceChildren(
      ...radar.views.filter(v => v.rainfall === rainfall).map(v => {
        if (v.id === radar.id) return element('a', { href: '/' + v.id, textContent: v.label, ariaCurrent: 'page' });
        if (v.available) return element('a', { href: '/' + v.id, textContent: v.label });
        return element('i', { className: 'none', textContent: v.label, title: 'No images from this radar' });
      }));
  }

  const nearby = new Map(radar.nearby.map(n => [n.direction, n]));
  $('nearby').replaceChildren(...Object.entries(arrows).map(([direction, arrow]) => {
    const n = nearby.get(direction);
    if (!n) return element('span');
    const name = `${n.name}, ${Math.round(n.distance_km)} km ${direction}`;
    return element('a', { href: '/' + n.id, textContent: arrow, title: name, ariaLabel: name });
  }));
}

function notice(text) {
  $('notice').hidden = !text;
  $('notice').textContent = text;
}

async function refresh() {
  const first = !radar;
  if (layer) await refreshLayers();
  try {
    const reply = await fetch('/api/' + productID);
    if (!reply.ok) throw new Error(await reply.text());
    radar = await reply.json();
  } catch (e) {
    notice(`Could not update the radar, will keep trying. ${e.message}`);
    return;
  }
  const newest = radar.frames.at(-1);
  if (!newest) notice('There are no images from this radar at the moment. It may be down: check its page on the Bureau\'s site.');
  else if (radar.stale) notice(`No new images since ${localTime(new Date(newest.time))}. The radar may be down: check its page on the Bureau's site.`);
  else notice('');
  if (first) street?.setRadar();
  drawPage();
  drawLayers();
  drawObservations();
  setFrames();
}

let sites = [];

async function listRadars() {
  const groups = new Map();
  sites = await (await fetch('/api/radars')).json();
  $('locate').disabled = false;
  for (const r of sites) {
    if (!groups.has(r.state)) groups.set(r.state, element('optgroup', { label: r.state }));
    groups.get(r.state).append(element('option', { value: r.id, textContent: r.name }));
  }
  $('radars').append(...groups.values());
  $('radars').value = productID.slice(3, -1);
  $('radars').onchange = () => { location.href = `/IDR${$('radars').value}${viewSuffix}`; };
}

// curl does not follow the redirect from http to https.
$('curl').textContent = `curl ${location.protocol === 'https:' ? location.origin : location.host}/${productID}`;
let refreshed = Date.now();
setInterval(() => {
  // Catches up as soon as a hidden tab is looked at again.
  if (document.hidden || Date.now() - refreshed < refreshMs) return;
  refreshed = Date.now();
  refresh();
}, 1000);
recolour();
setPlaying(true);
listPalettes();
listRadars();
offerStreets();
refresh();
